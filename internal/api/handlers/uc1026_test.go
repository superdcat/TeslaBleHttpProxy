package handlers

// UC1026: wake-up rule, bounded refresh, key forms that cannot be read, panic of a shared read.
// No vehicle, no Bluetooth.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

// AC1: the rule "wake the vehicle" is the one of 2.3.0, in one place.
func TestWakeupRequested(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  bool
	}{
		{"wakeup=true", "wakeup=true", true},
		{"with endpoints", "endpoints=charge_state&wakeup=true", true},
		{"TRUE", "wakeup=TRUE", false},
		{"1", "wakeup=1", false},
		{"false then true", "wakeup=false&wakeup=true", false},
		{"true then false", "wakeup=true&wakeup=false", true},
		{"empty", "wakeup=", false},
		{"absent", "", false},
		{"percent-encoded true", "wakeup=%74rue", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/x?"+tt.query, nil)
			if got := WakeupRequested(req); got != tt.want {
				t.Errorf("WakeupRequested(%q) = %t, want %t", tt.query, got, tt.want)
			}
		})
	}
}

// refreshRouter serves RefreshStatus alone.
func refreshRouter() *mux.Router {
	router := mux.NewRouter()
	router.HandleFunc("/api/proxy/1/status/refresh", RefreshStatus).Methods("POST")
	return router
}

func refreshRequest(ctx context.Context) *http.Request {
	form := url.Values{"vin": {testVIN}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/api/proxy/1/status/refresh", strings.NewReader(form)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// waitGoroutines polls until the number of goroutines is back to baseline or the bound is reached.
func waitGoroutines(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > baseline {
		buf := make([]byte, 1<<16)
		t.Errorf("%d goroutine(s) left\n%s", n-baseline, buf[:runtime.Stack(buf, true)])
	}
}

// AC2: a refresh whose read never comes back answers the error envelope after the deadline.
func TestRefreshStatusAnswersAfterDeadline(t *testing.T) {
	previousConfig := config.AppConfig
	t.Cleanup(func() { config.AppConfig = previousConfig })
	config.AppConfig = &config.Config{VehicleDataCacheTime: 0}
	queuedCtx := make(chan context.Context, 2)
	useQueue(t, func(ctx context.Context, _ string, _ string, _ map[string]interface{}, _ *models.ApiResponse, _ bool) error {
		queuedCtx <- ctx
		return nil // accepted, never finished
	})
	logging.GetStorage() // starts its cleanup goroutine before the baseline

	t.Run("deadline", func(t *testing.T) {
		baseline := runtime.NumGoroutine() // the goroutine of the subtest included
		t.Cleanup(SetRefreshStatusTimeout(100 * time.Millisecond))
		rec := httptest.NewRecorder()
		begin := time.Now()
		ctx, hangUp := context.WithCancel(context.Background())
		defer hangUp()
		stop := time.AfterFunc(10*time.Second, hangUp) // a refresh without deadline must fail the test, not hang it
		defer stop.Stop()
		refreshRouter().ServeHTTP(rec, refreshRequest(ctx))
		if ctx.Err() != nil {
			t.Fatal("the refresh did not answer within 10 s of its 100 ms deadline")
		}
		if elapsed := time.Since(begin); elapsed < 100*time.Millisecond || elapsed > 5*time.Second {
			t.Errorf("answered after %v, want about 100 ms", elapsed)
		}
		if want := envelope(false, "context deadline exceeded", "vehicle_data"); rec.Code != http.StatusServiceUnavailable || rec.Body.String() != want {
			t.Errorf("got %d %s, want 503 %s", rec.Code, rec.Body.String(), want)
		}
		select {
		case ctx := <-queuedCtx:
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Errorf("context of the queued command = %v, want DeadlineExceeded", ctx.Err())
			}
		default:
			t.Error("nothing was queued")
		}
		waitGoroutines(t, baseline)
	})

	t.Run("witness: without the deadline the handler keeps waiting", func(t *testing.T) {
		t.Cleanup(SetRefreshStatusTimeout(time.Hour))
		ctx, hangUp := context.WithCancel(context.Background())
		t.Cleanup(hangUp)
		done := make(chan struct{})
		go func() {
			defer close(done)
			refreshRouter().ServeHTTP(httptest.NewRecorder(), refreshRequest(ctx))
		}()
		select {
		case <-done:
			t.Fatal("the handler returned without any deadline")
		case <-time.After(300 * time.Millisecond):
		}
		hangUp()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the handler still waits after the client hung up")
		}
	})
}

// keyTree lists the files below dir with their content, to show that nothing changed.
func keyTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			tree[path] = "<dir>"
			return nil
		}
		b, err := os.ReadFile(path)
		tree[path] = string(b)
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return tree
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// AC5: a form that cannot be read changes no key, whatever the way it is unreadable.
func TestKeyFormsUnreadableChangeNoKey(t *testing.T) {
	truncated := func() io.Reader {
		return io.MultiReader(strings.NewReader("role=owner"), iotest.ErrReader(io.ErrUnexpectedEOF))
	}
	const urlencoded = "application/x-www-form-urlencoded"
	tests := []struct {
		name        string
		handler     http.HandlerFunc
		message     string
		target      string
		contentType string
		body        func() io.Reader
	}{
		{"gen_keys truncated body", GenKeys, genKeysFormError, "/gen_keys", urlencoded, truncated},
		{"remove_keys truncated body, role in the URL", RemoveKeys, removeKeysFormError, "/remove_keys?role=owner", urlencoded, truncated},
		{"remove_keys truncated body, role in the body", RemoveKeys, removeKeysFormError, "/remove_keys", urlencoded, truncated},
		{"gen_keys malformed Content-Type", GenKeys, genKeysFormError, "/gen_keys", ";;;", func() io.Reader { return strings.NewReader("role=owner") }},
		{"remove_keys malformed Content-Type", RemoveKeys, removeKeysFormError, "/remove_keys?role=owner", ";;;", func() io.Reader { return strings.NewReader("role=owner") }},
		{"gen_keys multipart without boundary", GenKeys, genKeysFormError, "/gen_keys", "multipart/form-data", func() io.Reader { return strings.NewReader("role=owner") }},
		{"remove_keys multipart without boundary", RemoveKeys, removeKeysFormError, "/remove_keys?role=owner", "multipart/form-data", func() io.Reader { return strings.NewReader("role=owner") }},
		{"remove_keys badly encoded URL", RemoveKeys, removeKeysFormError, "/remove_keys?role=owner%zz", urlencoded, func() io.Reader { return strings.NewReader("") }},
		{"gen_keys badly encoded URL", GenKeys, genKeysFormError, "/gen_keys?role=owner%zz", urlencoded, func() io.Reader { return strings.NewReader("") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.MkdirAll("key/owner", 0o755); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"private.pem", "public.pem"} {
				if err := os.WriteFile(filepath.Join("key", "owner", name), []byte("pem of "+name), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			previous := control.Replace(nil)
			t.Cleanup(func() {
				control.Replace(previous)
				models.MainMessageStack.PopAll()
			})
			models.MainMessageStack.PopAll()
			before, instance := keyTree(t, "key"), control.Instance()

			req := httptest.NewRequest(http.MethodPost, tt.target, tt.body())
			req.Header.Set("Content-Type", tt.contentType)
			rec := httptest.NewRecorder()
			tt.handler(rec, req)

			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard" {
				t.Errorf("got %d Location %q, want 303 /dashboard", rec.Code, rec.Header().Get("Location"))
			}
			messages := models.MainMessageStack.PopAll()
			if len(messages) != 1 || messages[0].Title != "Error" || messages[0].Type != models.Error || messages[0].Message != tt.message {
				t.Errorf("messages %+v, want one Error %q", messages, tt.message)
			}
			if after := keyTree(t, "key"); !sameTree(before, after) {
				t.Errorf("the key folder changed:\nbefore %v\nafter  %v", before, after)
			}
			if control.Instance() != instance {
				t.Error("the BLE control was set up again")
			}
		})
	}
}

// Positive control of the test above: the same form, readable, removes the keys.
func TestKeyFormMultipartIsStillRead(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("key/owner", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"private.pem", "public.pem"} {
		if err := os.WriteFile(filepath.Join("key", "owner", name), []byte("pem"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	previous := control.Replace(nil)
	t.Cleanup(func() {
		control.Replace(previous)
		models.MainMessageStack.PopAll()
	})
	models.MainMessageStack.PopAll()

	const boundary = "xxBOUNDARYxx"
	body := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"role\"\r\n\r\nowner\r\n--" + boundary + "--\r\n"
	req := httptest.NewRequest(http.MethodPost, "/remove_keys", strings.NewReader(body))
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	rec := httptest.NewRecorder()
	RemoveKeys(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status %d, want 303", rec.Code)
	}
	if _, err := os.Stat("key/owner/private.pem"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the key of the role owner was not removed: %v", err)
	}
	messages := models.MainMessageStack.PopAll()
	if len(messages) == 0 || messages[0].Type != models.Success {
		t.Errorf("messages %+v, want a success first", messages)
	}
}

// recentLog returns the entries of the log whose message is msg and whose field "Read" is key.
func recentLog(msg, key string) []logging.LogEntry {
	var found []logging.LogEntry
	for _, e := range logging.GetStorage().GetRecentEntries(2000) {
		if e.Message == msg && e.Fields["Read"] == key {
			found = append(found, e)
		}
	}
	return found
}

// AC6: a panic in the read of a flight is answered to every waiting client, and the group keeps serving.
func TestReadGroupRecoversPanic(t *testing.T) {
	t.Run("clients waiting and next read", func(t *testing.T) {
		g := newReadGroup(1)
		key := fmt.Sprintf("uc1026-panic/clients/%d", time.Now().UnixNano()) // the log is global: one key per run
		const clients = 5
		gate := make(chan struct{})
		run := func(context.Context) (readOutcome, <-chan struct{}) {
			<-gate
			panic("injected failure of the read")
		}
		outcomes := make(chan readOutcome, clients)
		for i := 0; i < clients; i++ {
			go func() {
				outcome, err := g.read(context.Background(), key, "owner", 30*time.Second, run)
				if err != nil {
					outcome = readOutcome{reason: "error: " + err.Error()}
				}
				outcomes <- outcome
			}()
		}
		deadline := time.Now().Add(5 * time.Second)
		for g.waiters(key) < clients && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if n := g.waiters(key); n != clients {
			t.Fatalf("%d clients waiting, want %d", n, clients)
		}
		close(gate)
		for i := 0; i < clients; i++ {
			select {
			case o := <-outcomes:
				if o.result || o.reason != readPanicReason || o.expired {
					t.Errorf("outcome %+v, want the reason %q", o, readPanicReason)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("a client was never answered")
			}
		}
		waitNoReadInFlight(t, g)

		next, err := g.read(context.Background(), key, "owner", 30*time.Second, func(context.Context) (readOutcome, <-chan struct{}) {
			return readOutcome{result: true}, nil
		})
		if err != nil || !next.result {
			t.Errorf("next read = %+v, %v, want a success", next, err)
		}
		waitNoReadInFlight(t, g)

		entries := recentLog("Shared read panicked, its clients get an error", key)
		if len(entries) != 1 {
			t.Fatalf("%d error entries for the panic, want 1", len(entries))
		}
		if _, hasStack := entries[0].Fields["Stack"]; hasStack || entries[0].Level != "error" {
			t.Errorf("error entry %+v: want level error and no stack", entries[0])
		}
		if text, _ := entries[0].Fields["Panic"].(string); !strings.Contains(text, "injected failure") || !strings.HasPrefix(text, "string") {
			t.Errorf("panic field %q, want its type and value", text)
		}
		stacks := recentLog("Stack of the panic of a shared read", key)
		if len(stacks) != 1 || stacks[0].Level != "debug" {
			t.Fatalf("stack entries %+v, want one at debug level", stacks)
		}
		if text, _ := stacks[0].Fields["Stack"].(string); len(text) == 0 || len(text) > maxLoggedStackBytes {
			t.Errorf("stack of %d bytes, want 1 to %d", len(text), maxLoggedStackBytes)
		}
	})

	t.Run("failing String method", func(t *testing.T) {
		g := newReadGroup(1)
		outcome, err := g.read(context.Background(), "uc1026-panic/stringer", "owner", 30*time.Second, func(context.Context) (readOutcome, <-chan struct{}) {
			panic(brokenStringer{})
		})
		if err != nil || outcome.reason != readPanicReason {
			t.Errorf("outcome %+v, %v, want the reason %q", outcome, err, readPanicReason)
		}
		waitNoReadInFlight(t, g)
	})

	t.Run("panic at the end of the budget runs the read once", func(t *testing.T) {
		previous := queuedReads
		t.Cleanup(func() { queuedReads = previous })
		g := newReadGroup(1)
		queuedReads = g
		var calls atomic.Int32
		run := func(ctx context.Context) (readOutcome, <-chan struct{}) {
			calls.Add(1)
			if _, ok := ctx.Deadline(); ok {
				<-ctx.Done() // the failure comes once the budget is spent: ctx.Err() is set
			}
			panic("late failure")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		outcome, err := readShared(ctx, "uc1026-panic/late", "owner", 60*time.Millisecond, run)
		if err != nil || outcome.reason != readPanicReason {
			t.Errorf("outcome %+v, %v, want the reason %q", outcome, err, readPanicReason)
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("the read ran %d times, want 1", n)
		}
		waitNoReadInFlight(t, g)
	})
}

// brokenStringer panics when it is formatted.
type brokenStringer struct{}

func (brokenStringer) String() string { panic("cannot be formatted") }

// AC6 through the handlers: a panic of the queue during a shared read gives a 503 and the
// next request is served.
func TestSharedReadPanicAnsweredThenServed(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		command string
		answer  func(t *testing.T) []byte
	}{
		{"body_controller_state", "/api/1/vehicles/" + testVIN + "/body_controller_state", "body-controller-state",
			func(t *testing.T) []byte { return vehicleStatusJSON(t, "vehicle_status_awake") }},
		{"connection_status", "/api/proxy/1/vehicles/" + testVIN + "/connection_status", "connection_status",
			func(*testing.T) []byte { return []byte(`{"in_range":true}`) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useCacheMaxAge(t, 0)
			var mu sync.Mutex
			calls := 0
			useQueue(t, func(_ context.Context, _ string, _ string, _ map[string]interface{}, response *models.ApiResponse, _ bool) error {
				mu.Lock()
				calls++
				first := calls == 1
				mu.Unlock()
				if first {
					panic("injected failure of the queue")
				}
				response.Result, response.Response = true, tt.answer(t)
				response.Finish()
				return nil
			})
			get := func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				commandRouter().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.target, nil))
				return rec
			}

			rec := get()
			if want := envelope(false, readPanicReason, tt.command); rec.Code != http.StatusServiceUnavailable || rec.Body.String() != want {
				t.Errorf("first request: got %d %s, want 503 %s", rec.Code, rec.Body.String(), want)
			}
			rec = get()
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result":true`) {
				t.Errorf("second request: got %d %s, want 200 with a result", rec.Code, rec.Body.String())
			}
		})
	}
}
