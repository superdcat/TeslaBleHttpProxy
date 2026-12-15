package routes

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/config"
)

// newTestRouter builds the router with empty embedded file systems.
// Handlers that render templates (/dashboard, /logs) must never be served
// with it: only route matching is checked for them.
func newTestRouter() *mux.Router {
	return newRouter(embed.FS{}, embed.FS{})
}

func TestRootRedirectsToDashboard(t *testing.T) {
	router := newTestRouter()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("GET / returned status %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if location := rec.Header().Get("Location"); location != "/dashboard" {
		t.Errorf("GET / returned Location %q, want %q", location, "/dashboard")
	}
}

func TestVersionRouteServesInjectedVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
	}{
		{name: "fork prerelease", version: "2.3.0-tb.0"},
		{name: "upstream release", version: "2.3.0"},
		{name: "default", version: "*undefined*"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previous := config.Version
			config.Version = tt.version
			t.Cleanup(func() { config.Version = previous })

			router := newTestRouter()
			req := httptest.NewRequest(http.MethodGet, "/api/proxy/1/version", nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, want %d", rec.Code, http.StatusOK)
			}
			if contentType := rec.Header().Get("Content-Type"); contentType != "application/json" {
				t.Errorf("Content-Type %q, want %q", contentType, "application/json")
			}

			want := `{"response":{"result":true,"reason":"The request was successfully processed.","vin":"","command":"","response":{"version":"` +
				tt.version + `","flavor":"superdcat"}}}` + "\n"
			if got := rec.Body.String(); got != want {
				t.Errorf("body mismatch\n got: %q\nwant: %q", got, want)
			}

			// Existing clients decode the "version" field only.
			var ret struct {
				Response struct {
					Response struct{ Version string } `json:"response"`
				} `json:"response"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &ret); err != nil {
				t.Fatalf("invalid JSON: %v", err)
			}
			if got := ret.Response.Response.Version; got != tt.version {
				t.Errorf("decoded version %q, want %q", got, tt.version)
			}
		})
	}
}

func TestFrozenRoutesRegistered(t *testing.T) {
	router := newTestRouter()

	// For a non-matching request, gorilla/mux returns false and sets MatchErr:
	// ErrMethodMismatch when the path exists with another method, ErrNotFound
	// otherwise.
	tests := []struct {
		method    string
		path      string
		wantMatch bool
		wantErr   error
	}{
		{http.MethodPost, "/api/1/vehicles/VIN/command/flash_lights", true, nil},
		{http.MethodGet, "/api/1/vehicles/VIN/vehicle_data", true, nil},
		{http.MethodGet, "/api/1/vehicles/VIN/body_controller_state", true, nil},
		{http.MethodGet, "/api/proxy/1/vehicles/VIN/connection_status", true, nil},
		{http.MethodGet, "/api/proxy/1/version", true, nil},
		{http.MethodGet, "/api/proxy/1/capabilities", true, nil},
		{http.MethodGet, "/dashboard", true, nil},
		{http.MethodGet, "/logs", true, nil},
		{http.MethodGet, "/api/logs", true, nil},
		{http.MethodGet, "/api/logs/stats", true, nil},
		{http.MethodGet, "/api/proxy/1/status", true, nil},
		{http.MethodPost, "/api/proxy/1/status/refresh", true, nil},
		// fork: D-1024-06, the key routes take POST only since wimaha 2.5.0.
		{http.MethodPost, "/gen_keys", true, nil},
		{http.MethodPost, "/remove_keys", true, nil},
		{http.MethodPost, "/activate_key", true, nil},
		{http.MethodPost, "/send_key", true, nil},
		{http.MethodGet, "/static/x", true, nil},
		{http.MethodGet, "/nope", false, mux.ErrNotFound},
		{http.MethodGet, "/send_key", false, mux.ErrMethodMismatch},
		{http.MethodGet, "/gen_keys", false, mux.ErrMethodMismatch},
		{http.MethodGet, "/remove_keys", false, mux.ErrMethodMismatch},
		{http.MethodGet, "/api/proxy/1/status/refresh", false, mux.ErrMethodMismatch},
		{http.MethodPost, "/api/proxy/1/status", false, mux.ErrMethodMismatch},
		{http.MethodPost, "/dashboard", false, mux.ErrMethodMismatch},
		{http.MethodPost, "/api/proxy/1/version", false, mux.ErrMethodMismatch},
		{http.MethodPost, "/api/proxy/1/capabilities", false, mux.ErrMethodMismatch},
		{http.MethodHead, "/api/proxy/1/capabilities", false, mux.ErrMethodMismatch},
		{http.MethodPost, "/api/proxy/1/vehicles/VIN/connection_status", false, mux.ErrMethodMismatch},
		{http.MethodHead, "/api/proxy/1/vehicles/VIN/connection_status", false, mux.ErrMethodMismatch},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			var match mux.RouteMatch
			matched := router.Match(req, &match)

			if !tt.wantMatch {
				if matched {
					t.Errorf("%s %s matched a route, want no match", tt.method, tt.path)
				}
				if !errors.Is(match.MatchErr, tt.wantErr) {
					t.Errorf("%s %s match error %v, want %v", tt.method, tt.path, match.MatchErr, tt.wantErr)
				}
				return
			}
			if !matched {
				t.Fatalf("%s %s matched no route", tt.method, tt.path)
			}
			if match.MatchErr != nil {
				t.Errorf("%s %s match error: %v", tt.method, tt.path, match.MatchErr)
			}
		})
	}
}

func TestCapabilitiesRouteListsProxyRoutes(t *testing.T) {
	t.Chdir(t.TempDir())

	rec := httptest.NewRecorder()
	newTestRouter().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/proxy/1/capabilities", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want %d", rec.Code, http.StatusOK)
	}

	var ret struct {
		Response struct {
			Response struct {
				API         int      `json:"api"`
				ProxyRoutes []string `json:"proxy_routes"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ret); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	if want := fmt.Sprintf("/api/proxy/%d/", ret.Response.Response.API); proxyRoutePrefix != want {
		t.Errorf("proxyRoutePrefix = %q, want %q (from api field)", proxyRoutePrefix, want)
	}

	// D-1024-07: the rule of UC1004 (last segment) gives "refresh" for /status/refresh.
	want := []string{"capabilities", "connection_status", "refresh", "status", "version"}
	if got := ret.Response.Response.ProxyRoutes; !slices.Equal(got, want) {
		t.Errorf("proxy_routes = %v, want %v", got, want)
	}
	for _, name := range ret.Response.Response.ProxyRoutes {
		if strings.Contains(name, "{") {
			t.Errorf("proxy route %q is not a literal segment", name)
		}
	}
}

func TestProxyRouteNames(t *testing.T) {
	ok := func(http.ResponseWriter, *http.Request) {}
	router := mux.NewRouter()
	router.HandleFunc("/api/proxy/1/version", ok).Methods("GET")
	router.HandleFunc("/api/proxy/1/vehicles/{vin}/connection_status", ok).Methods("GET")
	router.HandleFunc("/api/proxy/1/vehicles/{vin}/connection_status", ok).Methods("POST")
	router.HandleFunc("/api/1/vehicles/{vin}/vehicle_data", ok).Methods("GET")
	router.PathPrefix("/static/").HandlerFunc(ok)
	router.HandleFunc("/", ok)
	router.NewRoute().HandlerFunc(ok) // route without path

	want := []string{"connection_status", "version"}
	if got := proxyRouteNames(router); !slices.Equal(got, want) {
		t.Errorf("proxyRouteNames() = %v, want %v", got, want)
	}
	if got := proxyRouteNames(mux.NewRouter()); got == nil || len(got) != 0 {
		t.Errorf("empty router: got %#v, want empty non-nil slice", got)
	}
}

// The cross-origin protection of wimaha 2.5.0 (SetupRoutes) and the API token (UC1007) are two
// independent checks: a valid token does not exempt from the origin check, a same-origin request
// still needs the token, and trustedOrigins only exempt from the origin check (D-1024-02, AC5).
func TestCrossOriginAndTokenAreIndependent(t *testing.T) {
	t.Chdir(t.TempDir())
	previous := config.AppConfig
	t.Cleanup(func() { config.AppConfig = previous })
	config.AppConfig = &config.Config{CacheMaxAge: 5, VehicleDataCacheTime: 30, APIToken: config.NewAPIToken(testToken)}
	static := fstest.MapFS{}
	html := fstest.MapFS{"html/layout.html": {Data: []byte("page")}, "html/dashboard.html": {Data: []byte("")}}

	do := func(trusted []string, method, target, form string, headers map[string]string) int {
		var body io.Reader
		if form != "" {
			body = strings.NewReader(form)
		}
		req := httptest.NewRequest(method, "http://proxy:8080"+target, body)
		if form != "" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		SetupRoutes(static, html, trusted).ServeHTTP(rec, req)
		return rec.Code
	}

	// Basic routes with a side effect, the Bearer API command, each with its own credentials.
	type route struct{ method, target, form, authorization string }
	basicAuth := basic("anyone", testToken)
	bearerAuth := "Bearer " + testToken
	routes := []route{
		{"POST", "/api/proxy/1/status/refresh", "vin=nope", basicAuth},
		{"POST", "/gen_keys", "role=nope", basicAuth},
		{"POST", "/remove_keys", "role=nope", basicAuth},
		{"POST", "/api/1/vehicles/" + testVIN + "/command/flash_lights", "", bearerAuth},
	}
	for _, rt := range routes {
		t.Run(rt.method+" "+rt.target, func(t *testing.T) {
			auth := map[string]string{"Authorization": rt.authorization}
			with := func(extra map[string]string) map[string]string {
				h := map[string]string{"Authorization": rt.authorization}
				for k, v := range extra {
					h[k] = v
				}
				return h
			}
			// The handler is reached when the answer is neither the 403 of the protection nor the
			// 401 of the token check.
			reached := func(code int) bool { return code != http.StatusForbidden && code != http.StatusUnauthorized }

			if code := do(nil, rt.method, rt.target, rt.form, with(map[string]string{"Sec-Fetch-Site": "cross-site"})); code != http.StatusForbidden {
				t.Errorf("valid credentials + Sec-Fetch-Site cross-site: status %d, want 403", code)
			}
			if code := do(nil, rt.method, rt.target, rt.form, with(map[string]string{"Origin": "http://evil.example"})); code != http.StatusForbidden {
				t.Errorf("valid credentials + foreign Origin: status %d, want 403", code)
			}
			if code := do(nil, rt.method, rt.target, rt.form, with(map[string]string{"Origin": "http://proxy:8080"})); !reached(code) {
				t.Errorf("valid credentials + same Origin: status %d, want the handler", code)
			}
			if code := do(nil, rt.method, rt.target, rt.form, auth); !reached(code) {
				t.Errorf("valid credentials, no Origin nor Sec-Fetch-Site (curl, evcc): status %d, want the handler", code)
			}
			if code := do(nil, rt.method, rt.target, rt.form, map[string]string{"Origin": "http://proxy:8080"}); code != http.StatusUnauthorized {
				t.Errorf("same Origin without credentials: status %d, want 401", code)
			}
			// trustedOrigins exempt from the origin check only, not from the token.
			trusted := []string{"http://front.example"}
			if code := do(trusted, rt.method, rt.target, rt.form, with(map[string]string{"Origin": "http://front.example"})); !reached(code) {
				t.Errorf("trusted Origin + credentials: status %d, want the handler", code)
			}
			if code := do(trusted, rt.method, rt.target, rt.form, map[string]string{"Origin": "http://front.example"}); code != http.StatusUnauthorized {
				t.Errorf("trusted Origin without credentials: status %d, want 401", code)
			}
		})
	}
}
