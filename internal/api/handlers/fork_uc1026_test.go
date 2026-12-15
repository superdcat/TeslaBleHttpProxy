package handlers_test

// UC1026, end to end: HTTP server -> protection -> router -> handler -> BLE queue -> simulated car.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wimaha/TeslaBleHttpProxy/internal/api/handlers"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/routes"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
)

func wakeupPath(vin string) string {
	return "/api/1/vehicles/" + vin + "/vehicle_data?endpoints=charge_state&wakeup=true"
}

// AC1: a page of another site cannot wake the car: the answer is the one of the protection to a
// cross-site POST, and the car is not contacted.
func TestHTTPCrossSiteWakeupNeverReachesCar(t *testing.T) {
	cases := map[string]map[string]string{
		"sec-fetch-site cross-site": {"Sec-Fetch-Site": "cross-site"},
		"sec-fetch-site same-site":  {"Sec-Fetch-Site": "same-site"},
		"hostile origin":            {"Origin": "http://evil.example"},
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			vin := newVin()
			p := startProxy(t, vin)
			p.car.Do(func(c *fakecar.Car) { c.Asleep = true })

			wantCode, wantBody := p.raw("POST", "/api/1/vehicles/"+vin+"/command/flash_lights", "", headers)
			if wantCode != http.StatusForbidden {
				t.Fatalf("the protection answers %d to the POST, want 403", wantCode)
			}
			code, body := p.raw("GET", wakeupPath(vin), "", headers)

			if code != wantCode || body != wantBody {
				t.Errorf("got %d %q, want the answer of the protection %d %q", code, body, wantCode, wantBody)
			}
			if calls := p.car.Calls(); len(calls) != 0 {
				t.Errorf("the car was contacted: %v", p.car.Methods())
			}
			if n := p.car.Count("Wakeup"); n != 0 {
				t.Errorf("Wakeup count = %d, want 0", n)
			}
		})
	}
}

// The same request wakes the car as before when the protection would let a POST through.
func TestHTTPWakeupUnchangedWhenNotCrossSite(t *testing.T) {
	cases := []struct {
		name    string
		headers func(p *proxy) map[string]string
	}{
		// Known limit (UC1026, D-1026-08): a browser sends neither header to a plain-HTTP address on
		// the LAN for a no-cors GET, which is then indistinguishable from evcc or curl.
		{"known limit: no browser header", func(*proxy) map[string]string { return nil }},
		{"same-origin", func(*proxy) map[string]string { return map[string]string{"Sec-Fetch-Site": "same-origin"} }},
		{"none", func(*proxy) map[string]string { return map[string]string{"Sec-Fetch-Site": "none"} }},
		{"origin of the server", func(p *proxy) map[string]string { return map[string]string{"Origin": p.server.URL} }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			vin := newVin()
			p := startProxy(t, vin)
			p.car.Do(func(c *fakecar.Car) { c.Asleep = true })

			code, body := p.raw("GET", wakeupPath(vin), "", tt.headers(p))

			if code != http.StatusOK {
				t.Errorf("got %d %q, want 200", code, body)
			}
			if n := p.car.Count("Wakeup"); n != 1 {
				t.Errorf("Wakeup count = %d, want 1", n)
			}
		})
	}
}

// An origin of trustedOrigins keeps its wake-up: a page of the user (Home Assistant) is not "another site".
func TestHTTPWakeupFromTrustedOriginWakes(t *testing.T) {
	vin := newVin()
	p := startProxy(t, vin)
	p.car.Do(func(c *fakecar.Car) { c.Asleep = true })
	trusting := httptest.NewServer(routes.SetupRoutes(fstest.MapFS{}, os.DirFS("../../.."), []string{"http://ha.example:8123"}))
	t.Cleanup(trusting.Close)
	get := func(url string, headers map[string]string) int {
		req, err := http.NewRequest(http.MethodGet, url+wakeupPath(vin), nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res.StatusCode
	}

	if code := get(trusting.URL, map[string]string{"Origin": "http://evil.example"}); code != http.StatusForbidden {
		t.Errorf("hostile origin: %d, want 403", code)
	}
	if n := p.car.Count("Wakeup"); n != 0 {
		t.Fatalf("Wakeup count = %d after a refusal, want 0", n)
	}
	if code := get(trusting.URL, map[string]string{"Origin": "http://ha.example:8123"}); code != http.StatusOK {
		t.Errorf("trusted origin: %d, want 200", code)
	}
	if n := p.car.Count("Wakeup"); n != 1 {
		t.Errorf("Wakeup count = %d, want 1", n)
	}
}

// A cross-site GET that does not wake the car is not touched: a page may read the cached data.
func TestHTTPCrossSiteReadWithoutWakeupUnchanged(t *testing.T) {
	vin := newVin()
	p := startProxy(t, vin)
	headers := map[string]string{"Sec-Fetch-Site": "cross-site"}

	for _, path := range []string{
		"/api/1/vehicles/" + vin + "/vehicle_data?endpoints=charge_state",
		"/api/1/vehicles/" + vin + "/vehicle_data?endpoints=charge_state&wakeup=false",
		"/api/1/vehicles/" + vin + "/vehicle_data?endpoints=charge_state&wakeup=TRUE",
	} {
		if code, body := p.raw("GET", path, "", headers); code != http.StatusOK {
			t.Errorf("GET %s: %d %q, want 200", path, code, body)
		}
	}
}

// AC2: a refresh that gets no answer from the vehicle ends at its deadline and frees the queue.
func TestHTTPRefreshStatusDeadlineFreesQueue(t *testing.T) {
	t.Cleanup(handlers.SetRefreshStatusTimeout(200 * time.Millisecond)) // restored after the server closed
	vin := newVin()
	p := startProxy(t, vin)
	p.car.HangNext("Dial")

	begin := time.Now()
	type answer struct {
		code int
		resp models.Response
	}
	answered := make(chan answer, 1)
	go func() {
		code, resp := p.refresh(vin, false, nil)
		answered <- answer{code, resp}
	}()
	var got answer
	select {
	case got = <-answered:
	case <-time.After(10 * time.Second): // a refresh without deadline must fail the test, not hang it
		t.Fatal("the refresh did not answer within 10 s of its 200 ms deadline")
	}
	code, resp := got.code, got.resp
	if code != http.StatusServiceUnavailable || resp.Result || resp.Reason != "context deadline exceeded" || resp.Command != "vehicle_data" {
		t.Fatalf("refresh: %d %+v, want 503 context deadline exceeded", code, resp)
	}
	if elapsed := time.Since(begin); elapsed > 5*time.Second {
		t.Errorf("the refresh answered after %v, want about 200 ms", elapsed)
	}

	begin = time.Now()
	code, resp = p.do("POST", "/api/1/vehicles/"+vin+"/command/flash_lights?wait=true", "")
	wantStatus(t, code, resp, http.StatusOK)
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Errorf("the next command waited %v, want the queue to be free", elapsed)
	}
}
