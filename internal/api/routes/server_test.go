package routes

// UC1025 AC4: delays of the HTTP server and bound on request bodies. No vehicle, no Bluetooth.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	charmlog "github.com/charmbracelet/log"
	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/handlers"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
)

// serveOn serves srv on a local port until the end of the test and returns its address.
func serveOn(t *testing.T, srv *http.Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func TestNewServerTimeouts(t *testing.T) {
	srv := NewServer(":8080", http.NotFoundHandler())
	if srv.Addr != ":8080" || srv.Handler == nil {
		t.Errorf("Addr %q, Handler %v", srv.Addr, srv.Handler)
	}
	if srv.ReadHeaderTimeout != 10*time.Second || srv.ReadTimeout != 30*time.Second || srv.IdleTimeout != 120*time.Second {
		t.Errorf("delays %v / %v / %v, want 10 s / 30 s / 120 s", srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v: a command with wait=true may answer after 90 s", srv.WriteTimeout)
	}
	// fork: UC1026 — 60 KiB, to which net/http adds 4 KiB: 64 KiB of headers at most
	if srv.MaxHeaderBytes != 60<<10 {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, 60<<10)
	}
}

func TestServerClosesSilentConnection(t *testing.T) {
	addr := serveOn(t, newServer("", http.NotFoundHandler(), 100*time.Millisecond, time.Second, time.Second))
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	begin := time.Now()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = conn.Read(make([]byte, 1))
	var timeout net.Error
	if elapsed := time.Since(begin); err == nil || (errors.As(err, &timeout) && timeout.Timeout()) || elapsed > 3*time.Second {
		t.Errorf("read = %v after %v, want the connection closed by the server soon after 100 ms", err, elapsed)
	}
}

func TestServerCutsSlowBody(t *testing.T) {
	var mu sync.Mutex
	var bodyErr error
	handled := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		mu.Lock()
		bodyErr = err
		mu.Unlock()
		close(handled)
	})
	addr := serveOn(t, newServer("", handler, time.Second, 200*time.Millisecond, time.Second))
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// 100 bytes announced, 4 sent.
	if _, err := conn.Write([]byte("POST /x HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\nabcd")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-handled:
	case <-time.After(3 * time.Second):
		t.Fatal("the slow body was not cut")
	}
	mu.Lock()
	defer mu.Unlock()
	if bodyErr == nil {
		t.Error("the handler read the body in full: want an error")
	}
}

func TestReadRequestBodyBoundsBody(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{"empty", 0, false},
		{"small", 100, false},
		{"limit", handlers.MaxRequestBody, false},
		{"over the limit", handlers.MaxRequestBody + 1, true},
		{"100 KiB", 100 << 10, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got int
			var err error
			handler := readRequestBody(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				var b []byte
				b, err = io.ReadAll(r.Body)
				got = len(b)
			}))
			req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(strings.Repeat("a", tt.size)))
			handler.ServeHTTP(httptest.NewRecorder(), req)
			switch {
			case tt.wantErr && err == nil:
				t.Errorf("read %d bytes without error, want an error", got)
			case !tt.wantErr && (err != nil || got != tt.size):
				t.Errorf("read %d bytes, error %v, want %d bytes", got, err, tt.size)
			}
			if tt.wantErr {
				var tooLarge *http.MaxBytesError
				if !errors.As(err, &tooLarge) {
					t.Errorf("error %v, want *http.MaxBytesError", err)
				}
			}
		})
	}
}

// longHandler waits longer than the read delay of the servers below and reports its context.
func longHandler(ctxErr chan<- error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(600 * time.Millisecond)
		ctxErr <- r.Context().Err()
		_, _ = io.WriteString(w, "ok")
	})
}

func getOnce(t *testing.T, addr string) {
	t.Helper()
	res, err := http.Get("http://" + addr + "/long")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
}

// ReadTimeout alone may cancel the context of a request that is still handled after it: the reason
// why readRequestBody lifts it (witness of the tests below). The net/http of Go 1.27 clears the
// delay itself when its background read starts (connReader.startBackgroundRead), so the witness is
// skipped there: the lift is then a guard against another version of net/http.
func TestReadTimeoutAloneCancelsLongHandler(t *testing.T) {
	ctxErr := make(chan error, 1)
	addr := serveOn(t, &http.Server{Handler: longHandler(ctxErr), ReadTimeout: 200 * time.Millisecond})
	getOnce(t, addr)
	if err := <-ctxErr; err == nil {
		t.Skip("this net/http does not cancel the context of a long request at ReadTimeout: readRequestBody lifts a delay that is already lifted")
	}
}

func TestLongHandlerKeepsRequestContext(t *testing.T) {
	ctxErr := make(chan error, 1)
	addr := serveOn(t, newServer("", longHandler(ctxErr), 100*time.Millisecond, 200*time.Millisecond, time.Second))
	getOnce(t, addr)
	if err := <-ctxErr; err != nil {
		t.Errorf("the context of the request ended: %v", err)
	}
}

// A command that waits for the vehicle longer than the read delay is not cut.
func TestCommandOutlivesReadTimeout(t *testing.T) {
	previousConfig := config.AppConfig
	config.AppConfig = &config.Config{}
	t.Cleanup(func() { config.AppConfig = previousConfig })
	const vin = "TESLABLE000000001"
	car := fakecar.New(vin)
	bc := control.New(fakecar.PrivateKey(), func(ctx context.Context, vin string) (control.Car, bool, error) {
		select {
		case <-time.After(600 * time.Millisecond): // the vehicle is slow to answer
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
		c, retry, err := car.Dial(ctx, vin)
		if err != nil {
			return nil, retry, err
		}
		return c, false, nil
	})
	bc.Timing = control.Timing{LoopDelay: time.Millisecond, RetryDelay: time.Millisecond, ConnectionTimeout: 200 * time.Millisecond}
	loopDone := make(chan struct{})
	go func() { defer close(loopDone); bc.Loop() }()
	previous := control.Replace(bc)
	t.Cleanup(func() {
		control.Replace(previous)
		bc.Stop()
		<-loopDone
	})
	router := SetupRoutes(fstest.MapFS{}, fstest.MapFS{}, nil)

	post := func(srv *http.Server) (int, models.Response) {
		addr := serveOn(t, srv)
		res, err := http.Post("http://"+addr+"/api/1/vehicles/"+vin+"/command/flash_lights?wait=true", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var ret models.Ret
		if err := json.NewDecoder(res.Body).Decode(&ret); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, ret.Response
	}

	code, resp := post(newServer("", router, 100*time.Millisecond, 200*time.Millisecond, time.Second))
	if code != http.StatusOK || !resp.Result {
		t.Errorf("with the server of the proxy: %d %+v, want 200 result true", code, resp)
	}
	// Witness: with the delay alone, the same command is canceled by the net/http that needs the lift.
	code, resp = post(&http.Server{Handler: router, ReadTimeout: 200 * time.Millisecond})
	switch {
	case code == http.StatusServiceUnavailable && resp.Reason == "context canceled":
	case code == http.StatusOK && resp.Result:
		t.Log("witness: this net/http does not cancel at ReadTimeout (see TestReadTimeoutAloneCancelsLongHandler)")
	default:
		t.Errorf("witness: %d %+v", code, resp)
	}
}

// deadlineWriter records the calls to SetReadDeadline, as the writer of net/http does.
type deadlineWriter struct {
	*httptest.ResponseRecorder
	calls []time.Time
	err   error
}

func (w *deadlineWriter) SetReadDeadline(t time.Time) error {
	w.calls = append(w.calls, t)
	return w.err
}

func TestReadRequestBodyLiftsReadDeadline(t *testing.T) {
	tests := []struct {
		name      string
		size      int
		err       error
		wantCalls int
		wantWarn  bool
	}{
		{"body read", 10, nil, 1, false},
		{"empty body", 0, nil, 1, false},
		{"body too large", handlers.MaxRequestBody + 1, nil, 0, false},
		{"lift fails", 10, errors.New("not supported"), 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			charmlog.SetOutput(&out)
			charmlog.SetLevel(charmlog.WarnLevel)
			t.Cleanup(func() { charmlog.SetOutput(os.Stderr) })
			w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder(), err: tt.err}
			handler := readRequestBody(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(strings.Repeat("a", tt.size))))
			if len(w.calls) != tt.wantCalls {
				t.Fatalf("%d calls to SetReadDeadline, want %d", len(w.calls), tt.wantCalls)
			}
			for _, c := range w.calls {
				if !c.IsZero() {
					t.Errorf("deadline %v, want the zero time", c)
				}
			}
			if warned := strings.Contains(out.String(), "Cannot lift the read deadline"); warned != tt.wantWarn {
				t.Errorf("warning %t, want %t (%q)", warned, tt.wantWarn, out.String())
			}
		})
	}
}
