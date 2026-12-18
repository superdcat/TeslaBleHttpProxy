package routes

// UC1026: cross-site wake-up, write deadline of the pages, bound on the headers, key forms cut
// short. No vehicle, no Bluetooth (the tests of the deadline use the simulated car).

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/handlers"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
)

// follow serves req and follows the redirects of the router (a canonical path), at most three,
// with the same method and headers.
func follow(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	for hops := 0; ; hops++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		loc := rec.Header().Get("Location")
		if hops == 3 || loc == "" || (rec.Code != http.StatusMovedPermanently && rec.Code != http.StatusPermanentRedirect) {
			return rec
		}
		if !strings.HasPrefix(loc, "http") {
			loc = "http://proxy:8080" + loc
		}
		next := httptest.NewRequest(req.Method, loc, nil)
		next.Header = req.Header.Clone()
		req = next
	}
}

// AC1: the answer to a cross-site wake-up is the one of the protection to a cross-site POST, with
// and without API token, and requests that do not wake the car are left alone.
func TestCrossSiteWakeupAnswersLikeProtection(t *testing.T) {
	isolate(t)
	type setting struct {
		name  string
		token string
		auth  string // Authorization header of the GET
	}
	settings := []setting{
		{"without token", "", ""},
		{"token, valid credentials", testToken, "Bearer " + testToken},
		{"token, no credentials", testToken, ""},
	}
	headerSets := map[string]map[string]string{
		"no browser header": nil,
		"cross-site":        {"Sec-Fetch-Site": "cross-site"},
		"same-site":         {"Sec-Fetch-Site": "same-site"},
		"same-origin":       {"Sec-Fetch-Site": "same-origin"},
		"none":              {"Sec-Fetch-Site": "none"},
		"hostile origin":    {"Origin": "http://evil.example"},
		"origin of host":    {"Origin": "http://proxy:8080"},
	}
	refused := map[string]bool{"cross-site": true, "same-site": true, "hostile origin": true}
	queries := []struct {
		query string
		wakes bool
	}{{"?wakeup=true", true}, {"?endpoints=charge_state&wakeup=true", true}, {"?wakeup=TRUE", false}, {"", false}}

	for _, s := range settings {
		useToken(t, s.token)
		for name, headers := range headerSets {
			// What the protection answers to a POST carrying the same headers.
			post := commandRequest(headers)
			want := httptest.NewRecorder()
			SetupRoutes(fstest.MapFS{}, fstest.MapFS{}, nil).ServeHTTP(want, post)

			for _, q := range queries {
				t.Run(s.name+"/"+name+"/"+q.query, func(t *testing.T) {
					req := httptest.NewRequest(http.MethodGet, "http://proxy:8080/api/1/vehicles/"+testVIN+"/vehicle_data"+q.query, nil)
					for k, v := range headers {
						req.Header.Set(k, v)
					}
					if s.auth != "" {
						req.Header.Set("Authorization", s.auth)
					}
					rec := httptest.NewRecorder()
					SetupRoutes(fstest.MapFS{}, fstest.MapFS{}, nil).ServeHTTP(rec, req)

					if q.wakes && refused[name] {
						if want.Code != http.StatusForbidden {
							t.Fatalf("the protection answers %d to the POST, want 403", want.Code)
						}
						if rec.Code != want.Code || rec.Body.String() != want.Body.String() || rec.Header().Get("Content-Type") != want.Header().Get("Content-Type") {
							t.Errorf("got %d %q (%s), want %d %q (%s)", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"),
								want.Code, want.Body.String(), want.Header().Get("Content-Type"))
						}
						return
					}
					// Not refused: the token check, then the handler (503: no BLE control in this test).
					wantCode := http.StatusServiceUnavailable
					if s.token != "" && s.auth == "" {
						wantCode = http.StatusUnauthorized
					}
					if rec.Code != wantCode {
						t.Errorf("status %d (%q), want %d", rec.Code, rec.Body.String(), wantCode)
					}
				})
			}
		}
	}
}

// spyRouter is the router of the tests of the bypasses: the route of vehicle_data records whether
// the wake-up reaches its handler.
func spyRouter(reached *atomic.Int32) *mux.Router {
	router := mux.NewRouter()
	router.HandleFunc(vehicleDataTemplate, func(w http.ResponseWriter, r *http.Request) {
		if handlers.WakeupRequested(r) {
			reached.Add(1)
		}
	}).Methods(http.MethodGet)
	return router
}

// Ways of writing the request that could slip past the check: the car must not be woken from
// another site by any of them, and each is a wake-up when no header is sent (so that the vector
// is a real one), except where the table says the handler never sees "wakeup=true".
func TestCrossSiteWakeupBypassVectors(t *testing.T) {
	base := "/api/1/vehicles/" + testVIN + "/vehicle_data"
	tests := []struct {
		name   string
		method string
		target string
		wakes  bool // the handler asks for a wake-up when no header is sent
	}{
		{"plain", "GET", base + "?wakeup=true", true},
		{"double slash", "GET", "/" + base + "?wakeup=true", true},
		{"dot segment", "GET", "/./" + base[1:] + "?wakeup=true", true},
		{"dot segment before the route", "GET", "/api/1/vehicles/" + testVIN + "/./vehicle_data?wakeup=true", true},
		{"encoded dot segment", "GET", "/api/1/vehicles/" + testVIN + "/%2e/vehicle_data?wakeup=true", true},
		{"encoded slash", "GET", "/api%2F1/vehicles/" + testVIN + "/vehicle_data?wakeup=true", true},
		{"trailing slash", "GET", base + "/?wakeup=true", false},
		{"lowercase VIN", "GET", "/api/1/vehicles/" + strings.ToLower(testVIN) + "/vehicle_data?wakeup=true", true},
		{"HEAD", "HEAD", base + "?wakeup=true", false},
		{"TRUE", "GET", base + "?wakeup=TRUE", false},
		{"percent-encoded true", "GET", base + "?wakeup=%74rue", true},
		{"true then false", "GET", base + "?wakeup=true&wakeup=false", true},
		{"false then true", "GET", base + "?wakeup=false&wakeup=true", false},
		{"semicolon", "GET", base + "?wakeup=true;x=1", false},
		{"semicolon before", "GET", base + "?x=1;wakeup=true", false},
		{"with endpoints", "GET", base + "?endpoints=charge_state;climate_state&wakeup=true", true},
		{"fragment-looking", "GET", base + "?wakeup=true%23", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			serveWith := func(headers map[string]string) int32 {
				var reached atomic.Int32
				protection := http.NewCrossOriginProtection()
				handler := protection.Handler(refuseCrossSiteWakeup(protection, spyRouter(&reached)))
				req := httptest.NewRequest(tt.method, "http://proxy:8080"+tt.target, nil)
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				follow(handler, req)
				return reached.Load()
			}
			if got := serveWith(nil); (got > 0) != tt.wakes {
				t.Fatalf("without header the handler was asked to wake %d time(s), want wakes=%t", got, tt.wakes)
			}
			for _, headers := range []map[string]string{{"Sec-Fetch-Site": "cross-site"}, {"Origin": "http://evil.example"}} {
				if got := serveWith(headers); got != 0 {
					t.Errorf("%v: the handler was asked to wake %d time(s) from another site", headers, got)
				}
			}
		})
	}
}

// The template that refuseCrossSiteWakeup guards is the route of the router that reads the parameter wakeup.
func TestVehicleDataTemplateMatchesRouter(t *testing.T) {
	router := newTestRouter()
	var routes []*mux.Route
	_ = router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		if template, err := route.GetPathTemplate(); err == nil && template == vehicleDataTemplate {
			routes = append(routes, route)
		}
		return nil
	})
	if len(routes) != 1 {
		t.Fatalf("%d routes with the template %q, want 1", len(routes), vehicleDataTemplate)
	}
	methods, err := routes[0].GetMethods()
	if err != nil || len(methods) != 1 || methods[0] != http.MethodGet {
		t.Errorf("methods %v (%v), want GET only", methods, err)
	}
	got := reflect.ValueOf(routes[0].GetHandler()).Pointer()
	if want := reflect.ValueOf(http.HandlerFunc(handlers.VehicleData)).Pointer(); got != want {
		t.Error("the route of the template is not handled by handlers.VehicleData")
	}
	req := httptest.NewRequest(http.MethodGet, vehicleDataTemplate+"?wakeup=true", nil)
	if !wakesVehicle(router, req) {
		t.Error("wakesVehicle does not recognize the request that wakes the vehicle")
	}
	for _, other := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/1/vehicles/"+testVIN+"/body_controller_state?wakeup=true", nil),
		httptest.NewRequest(http.MethodGet, "/api/1/vehicles/"+testVIN+"/vehicle_data?wakeup=1", nil),
		httptest.NewRequest(http.MethodPost, "/api/1/vehicles/"+testVIN+"/vehicle_data?wakeup=true", nil),
	} {
		if wakesVehicle(router, other) {
			t.Errorf("%s %s taken for a wake-up", other.Method, other.URL)
		}
	}
	// The request must be left as it was found.
	copied := asStateChanging(req)
	if copied.Method != http.MethodPost || req.Method != http.MethodGet {
		t.Errorf("asStateChanging: copy %s, original %s", copied.Method, req.Method)
	}
}

// bigFile is the size of the answer of the tests of a client that stops reading: far above what
// the socket buffers of both sides can hold.
const bigFile = 64 << 20

// serveStalled serves a file of bigFile bytes with the router of the proxy on a local port, with
// small socket buffers on the side of the server, and signals each handler that returns.
func serveStalled(t *testing.T, timeout time.Duration) (addr string, handlerDone <-chan struct{}) {
	t.Helper()
	previous := pageWriteTimeout
	pageWriteTimeout = timeout
	t.Cleanup(func() { pageWriteTimeout = previous })
	static := fstest.MapFS{"static/big.bin": {Data: make([]byte, bigFile)}}
	router := SetupRoutes(static, fstest.MapFS{}, nil)
	done := make(chan struct{}, 4)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			router.ServeHTTP(w, r)
			done <- struct{}{}
		}),
		ConnState: func(c net.Conn, state http.ConnState) {
			if tcp, ok := c.(*net.TCPConn); ok && state == http.StateNew {
				_ = tcp.SetWriteBuffer(4096)
			}
		},
	}
	return serveOn(t, srv), done
}

// readStalled asks for the big file, reads a few KiB, waits for stall, then reads at most limit
// more bytes. It returns the bytes read in all, and the error that ended the reading.
func readStalled(t *testing.T, addr string, stall func(), limit int64) (int, error) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetReadBuffer(4096)
	}
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	if _, err := io.WriteString(conn, "GET /static/big.bin HTTP/1.1\r\nHost: proxy\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || res.ContentLength != bigFile {
		t.Fatalf("answer %d with %d bytes, want 200 with %d", res.StatusCode, res.ContentLength, bigFile)
	}
	head := make([]byte, 8<<10)
	n, err := io.ReadFull(res.Body, head)
	if err != nil {
		t.Fatal(err)
	}
	stall()
	rest, err := io.Copy(io.Discard, io.LimitReader(res.Body, limit))
	return n + int(rest), err
}

// AC3: a client that stops reading a large page is cut when the write deadline ends; the witness
// shows the same client served in full when no deadline is set.
func TestStalledLogsReaderIsCut(t *testing.T) {
	const deadline = 300 * time.Millisecond
	t.Run("cut", func(t *testing.T) {
		addr, handlerDone := serveStalled(t, deadline)
		total, err := readStalled(t, addr, func() {
			select {
			case <-handlerDone: // the handler gave up on the stalled client
			case <-time.After(20 * time.Second):
				t.Error("the handler still writes 20 s after the deadline")
			}
		}, bigFile)
		if err == nil && total == bigFile {
			t.Errorf("the whole file was read although the client stalled for more than %v", deadline)
		}
	})
	t.Run("witness: no deadline", func(t *testing.T) {
		// After the stall the witness reads witnessRead more bytes, far above what the 4 KiB socket
		// buffers hold, but not the whole file: with windows that small, Linux loopback moves about
		// 50 KB/s, and 64 MiB did not fit in the 60 s of the connection (CI of 2.5.0-tb.3).
		const witnessRead = 256 << 10
		addr, handlerDone := serveStalled(t, time.Hour)
		total, err := readStalled(t, addr, func() {
			select {
			case <-handlerDone:
				t.Error("the handler returned while the client did not read")
			case <-time.After(3 * deadline):
			}
		}, witnessRead)
		if err != nil || total != 8<<10+witnessRead {
			t.Errorf("read %d bytes (%v) after the stall, want %d: the connection was cut without a deadline", total, err, 8<<10+witnessRead)
		}
	})
}

// slowCar is a simulated vehicle that takes delay to connect.
func slowCar(t *testing.T, vin string, delay time.Duration) *fakecar.Car {
	t.Helper()
	previousConfig := config.AppConfig
	config.AppConfig = &config.Config{}
	t.Cleanup(func() { config.AppConfig = previousConfig })
	car := fakecar.New(vin)
	bc := control.New(fakecar.PrivateKey(), func(ctx context.Context, vin string) (control.Car, bool, error) {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
		c, retry, err := car.Dial(ctx, vin)
		if err != nil {
			return nil, retry, err
		}
		return c, false, nil
	})
	bc.Timing = control.Timing{LoopDelay: time.Millisecond, RetryDelay: time.Millisecond, ConnectionTimeout: 100 * time.Millisecond}
	loopDone := make(chan struct{})
	go func() { defer close(loopDone); bc.Loop() }()
	previous := control.Replace(bc)
	t.Cleanup(func() {
		control.Replace(previous)
		bc.Stop()
		<-loopDone
	})
	return car
}

// AC3: the vehicle routes keep their duration: on one keep-alive connection, after a page that got
// its deadline, a command and a wake-up that last much longer than that deadline succeed.
func TestVehicleRoutesOutlivePageWriteDeadline(t *testing.T) {
	const (
		deadline = 150 * time.Millisecond
		delay    = 600 * time.Millisecond // the vehicle is slow to connect: 4 times the deadline
		vin      = "TESLABLE000000001"
	)
	previous := pageWriteTimeout
	pageWriteTimeout = deadline
	t.Cleanup(func() { pageWriteTimeout = previous })
	car := slowCar(t, vin, delay)
	addr := serveOn(t, newServer("", SetupRoutes(fstest.MapFS{}, fstest.MapFS{}, nil), time.Second, 5*time.Second, 30*time.Second))

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	reader := bufio.NewReader(conn)
	do := func(method, target string) (int, time.Duration) {
		t.Helper()
		begin := time.Now()
		if _, err := io.WriteString(conn, method+" "+target+" HTTP/1.1\r\nHost: proxy\r\nContent-Length: 0\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		res, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatalf("%s %s: %v", method, target, err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode, time.Since(begin)
	}

	if code, _ := do("GET", "/api/proxy/1/version"); code != http.StatusOK {
		t.Fatalf("version: %d", code)
	}
	for i, target := range []struct{ method, path string }{
		{"POST", "/api/1/vehicles/" + vin + "/command/flash_lights?wait=true"},
		{"GET", "/api/1/vehicles/" + vin + "/vehicle_data?endpoints=charge_state&wakeup=true"},
	} {
		// The connection of the first command closes after its timeout: the next one connects again.
		for deadline := time.Now().Add(10 * time.Second); car.Count("Disconnect") < i && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		code, took := do(target.method, target.path)
		if code != http.StatusOK {
			t.Errorf("%s %s: %d, want 200", target.method, target.path, code)
		}
		if took < 3*deadline {
			t.Errorf("%s %s lasted %v: the test needs at least %v to show that the deadline does not apply", target.method, target.path, took, 3*deadline)
		}
	}
}

// The classification of every route of the router: a deadline for the pages, none for the vehicle
// routes and the forms. A new route must be placed in one of the two.
var noWriteDeadline = []string{
	"/api/1/vehicles/{vin}/command/{command}",
	"/api/1/vehicles/{vin}/vehicle_data",
	"/api/1/vehicles/{vin}/body_controller_state",
	"/api/proxy/1/vehicles/{vin}/connection_status",
	"/api/proxy/1/status/refresh",
	"/gen_keys",
	"/remove_keys",
	"/activate_key",
	"/send_key",
}

// deadlineRecorder records the calls to SetWriteDeadline, as the writer of net/http does.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	w.deadlines = append(w.deadlines, t)
	return nil
}

// AC3: each page route gets the deadline, each other route none.
func TestPageRoutesHaveWriteDeadline(t *testing.T) {
	isolate(t)
	useToken(t, "")
	pages := []struct{ template, target string }{
		{"/", "/"},
		{"/dashboard", "/dashboard"},
		{"/logs", "/logs"},
		{"/api/logs", "/api/logs?limit=1"},
		{"/api/logs/stats", "/api/logs/stats"},
		{"/static/", "/static/css/style.css"},
		{"/api/proxy/1/version", "/api/proxy/1/version"},
		{"/api/proxy/1/capabilities", "/api/proxy/1/capabilities"},
		{"/api/proxy/1/status", "/api/proxy/1/status"},
	}
	if len(pageRoutes) != len(pages) {
		t.Errorf("pageRoutes has %d entries, the test %d", len(pageRoutes), len(pages))
	}
	router := newServedRouter()
	for _, p := range pages {
		t.Run(p.template, func(t *testing.T) {
			if !pageRoutes[p.template] {
				t.Fatalf("%q is not in pageRoutes", p.template)
			}
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			before := time.Now()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p.target, nil))
			if len(w.deadlines) != 1 {
				t.Fatalf("%d write deadlines set, want 1", len(w.deadlines))
			}
			if d := w.deadlines[0]; d.Before(before.Add(PageWriteTimeout)) || d.After(time.Now().Add(PageWriteTimeout)) {
				t.Errorf("deadline in %v, want %v from the entry into the handler", d.Sub(before), PageWriteTimeout)
			}
		})
	}
	for _, tc := range frozenRoutes() {
		if template := strings.SplitN(tc.target, "?", 2)[0]; pageRoutes[template] || strings.HasPrefix(template, "/static/") {
			continue
		}
		t.Run("none "+tc.method+" "+tc.target, func(t *testing.T) {
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.form))
			if tc.form != "" {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			router.ServeHTTP(w, req)
			if len(w.deadlines) != 0 {
				t.Errorf("%d write deadline(s) set on a route without deadline", len(w.deadlines))
			}
		})
	}
	if PageWriteTimeout != 30*time.Second {
		t.Errorf("PageWriteTimeout = %v, want 30 s (README, Request limits)", PageWriteTimeout)
	}
}

// A page route that gets the deadline when its handler is not given a writer that supports it is
// answered all the same (the recorder of the other tests of the package).
func TestPageRouteWithoutDeadlineSupportIsServed(t *testing.T) {
	isolate(t)
	useToken(t, "")
	rec := httptest.NewRecorder()
	newServedRouter().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/proxy/1/version", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
}

// Every route of the router is classified, in one list or in the other, and no entry is stale.
func TestWriteDeadlineTableMatchesRouter(t *testing.T) {
	seen := map[string]bool{}
	_ = newTestRouter().Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		template, err := route.GetPathTemplate()
		if err != nil {
			t.Errorf("route without path template")
			return nil
		}
		seen[template] = true
		free := false
		for _, t := range noWriteDeadline {
			free = free || t == template
		}
		if pageRoutes[template] == free {
			t.Errorf("route %q must be in exactly one of pageRoutes and the list of routes without deadline (in pageRoutes: %t)", template, pageRoutes[template])
		}
		return nil
	})
	for template := range pageRoutes {
		if !seen[template] {
			t.Errorf("pageRoutes entry %q matches no route", template)
		}
	}
	for _, template := range noWriteDeadline {
		if !seen[template] {
			t.Errorf("entry %q of the routes without deadline matches no route", template)
		}
	}
}

// rawRoundTrip sends raw to addr and returns the response, reading it with a deadline.
func rawRoundTrip(t *testing.T, addr string, raw func(conn net.Conn)) *http.Response {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	go raw(conn)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// AC4: headers above 64 KiB (60 KiB and the 4 KiB that net/http adds) get a 431 before any handler.
func TestHeadersOver64KiBAnswered431(t *testing.T) {
	request := func(pad int) func(net.Conn) {
		return func(conn net.Conn) {
			_, _ = io.WriteString(conn, "GET /x HTTP/1.1\r\nHost: proxy\r\nX-Pad: "+strings.Repeat("a", pad)+"\r\nConnection: close\r\n\r\n")
		}
	}
	serve := func(t *testing.T, srv *http.Server) (addr string, calls *atomic.Int32) {
		calls = new(atomic.Int32)
		srv.Handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) })
		return serveOn(t, srv), calls
	}

	t.Run("66 KiB", func(t *testing.T) {
		addr, calls := serve(t, NewServer("", nil))
		if res := rawRoundTrip(t, addr, request(66<<10)); res.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
			t.Errorf("status %d, want 431", res.StatusCode)
		}
		if n := calls.Load(); n != 0 {
			t.Errorf("the handler was called %d time(s)", n)
		}
	})
	t.Run("60 KiB", func(t *testing.T) {
		addr, calls := serve(t, NewServer("", nil))
		if res := rawRoundTrip(t, addr, request(60<<10)); res.StatusCode != http.StatusOK {
			t.Errorf("status %d, want 200", res.StatusCode)
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("the handler was called %d time(s), want 1", n)
		}
	})
	t.Run("witness: server without the limit", func(t *testing.T) {
		addr, calls := serve(t, &http.Server{})
		if res := rawRoundTrip(t, addr, request(66<<10)); res.StatusCode != http.StatusOK {
			t.Errorf("status %d, want 200", res.StatusCode)
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("the handler was called %d time(s), want 1", n)
		}
	})
}

// useKeys runs the test in a folder with the keys of the role owner, no BLE control, and returns
// a function that lists what the folder "key" holds.
func useKeys(t *testing.T) (keyFolder func() string) {
	t.Helper()
	isolate(t)
	useToken(t, "")
	if err := mkKeys(); err != nil {
		t.Fatal(err)
	}
	return listKeys
}

// AC5: a key form cut short on the network changes no key, whichever way it is cut.
func TestKeyFormCutShortChangesNoKey(t *testing.T) {
	const urlencoded = "Content-Type: application/x-www-form-urlencoded\r\n"
	tests := []struct {
		name    string
		path    string
		headers string
		body    string
		closeW  bool // half-close after the body: the body is truncated
		lies    bool // the client keeps its side open: the read delay cuts the body, the server closes
	}{
		{"gen_keys, short body then end of stream", "/gen_keys", urlencoded + "Content-Length: 100\r\n", "role=owner", true, false},
		{"remove_keys, short body then end of stream", "/remove_keys?role=owner", urlencoded + "Content-Length: 100\r\n", "", true, false},
		{"remove_keys, role in the truncated body", "/remove_keys", urlencoded + "Content-Length: 100\r\n", "role=owner", true, false},
		{"gen_keys, Content-Length that lies", "/gen_keys", urlencoded + "Content-Length: 100\r\n", "role=owner", false, true},
		{"remove_keys, Content-Length that lies", "/remove_keys?role=owner", urlencoded + "Content-Length: 100\r\n", "role=owner", false, true},
		{"gen_keys, body of 70 KiB", "/gen_keys", urlencoded + "Content-Length: 71680\r\n", "role=owner&pad=" + strings.Repeat("x", 70<<10-len("role=owner&pad=")), false, false},
		{"remove_keys, body of 70 KiB", "/remove_keys?role=owner", urlencoded + "Content-Length: 71680\r\n", strings.Repeat("x", 70<<10), false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listing := useKeys(t)
			before := listing()
			// The read delay (300 ms) cuts the Content-Length that lies, and the connection is closed.
			addr := serveOn(t, newServer("", SetupRoutes(fstest.MapFS{}, fstest.MapFS{}, nil), 5*time.Second, 300*time.Millisecond, 5*time.Second))

			connCh := make(chan net.Conn, 1)
			res := rawRoundTrip(t, addr, func(conn net.Conn) {
				connCh <- conn
				_, _ = io.WriteString(conn, "POST "+tt.path+" HTTP/1.1\r\nHost: proxy\r\n"+tt.headers+"\r\n"+tt.body)
				if tcp, ok := conn.(*net.TCPConn); ok && tt.closeW {
					_ = tcp.CloseWrite()
				}
			})
			if tt.lies {
				// The client keeps its side open: the server must still answer, then close the
				// connection instead of reading on, without a deadline, what never comes.
				conn := <-connCh
				_ = conn.SetReadDeadline(time.Now().Add(5*time.Second + 300*time.Millisecond))
				_, _ = io.Copy(io.Discard, res.Body)
				if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
					t.Errorf("the connection was not closed by the server: %v", err)
				}
			}

			if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/dashboard" {
				t.Errorf("got %d Location %q, want 303 /dashboard", res.StatusCode, res.Header.Get("Location"))
			}
			if after := listing(); after != before {
				t.Errorf("the keys changed:\nbefore %s\nafter  %s", before, after)
			}
			messages := models.MainMessageStack.PopAll()
			if len(messages) != 1 || messages[0].Type != models.Error {
				t.Errorf("messages %+v, want one error", messages)
			}
		})
	}
}
