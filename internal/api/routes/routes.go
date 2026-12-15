package routes

import (
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/handlers"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

// newRouter registers the routes of the proxy. The optional API token (apiToken, UC1007) is
// checked inside it, for the matched routes only; the cross-origin protection of SetupRoutes
// wraps it from outside, so the two checks stay independent.
func newRouter(static fs.FS, html fs.FS) *mux.Router {
	router := mux.NewRouter()
	// fork: UC1026 — write deadline of the pages; before the token check, so that a refusal has it too
	router.Use(limitPageWrite(pageWriteTimeout))
	// Optional API token (apiToken, UC1007): runs for the matched routes only.
	router.Use(requireAPIToken)

	// Define the endpoints
	///api/1/vehicles/{vehicle_tag}/command/set_charging_amps
	router.HandleFunc("/api/1/vehicles/{vin}/command/{command}", handlers.Command).Methods("POST")
	router.HandleFunc("/api/1/vehicles/{vin}/vehicle_data", handlers.VehicleData).Methods("GET")
	router.HandleFunc("/api/1/vehicles/{vin}/body_controller_state", handlers.BodyControllerState).Methods("GET")
	router.HandleFunc("/api/proxy/1/version", handlers.Version).Methods("GET")
	router.HandleFunc("/api/proxy/1/capabilities", handlers.Capabilities(func() []string { return proxyRouteNames(router) })).Methods("GET")
	router.HandleFunc("/api/proxy/1/vehicles/{vin}/connection_status", handlers.ConnectionStatus).Methods("GET")
	router.HandleFunc("/api/proxy/1/status", handlers.Status).Methods("GET")
	router.HandleFunc("/api/proxy/1/status/refresh", handlers.RefreshStatus).Methods("POST")
	router.HandleFunc("/dashboard", handlers.ShowDashboard(html)).Methods("GET")
	router.HandleFunc("/logs", handlers.ShowLogViewer(html)).Methods("GET")
	router.HandleFunc("/api/logs", handlers.GetLogs).Methods("GET")
	router.HandleFunc("/api/logs/stats", handlers.GetLogStats).Methods("GET")
	router.HandleFunc("/gen_keys", handlers.GenKeys).Methods("POST")
	router.HandleFunc("/remove_keys", handlers.RemoveKeys).Methods("POST")
	router.HandleFunc("/activate_key", handlers.ActivateKey).Methods("POST")
	router.HandleFunc("/send_key", handlers.SendKey).Methods("POST")
	router.PathPrefix("/static/").Handler(http.FileServer(http.FS(static)))

	// Redirect / to /dashboard (ported from Lenart12/TeslaBleHttpProxy 39f5307)
	router.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
	})

	return router
}

// SetupRoutes returns the router wrapped in cross-origin protection: state-changing requests a
// browser sends from another site are rejected, while clients that send neither Origin nor
// Sec-Fetch-Site (evcc, curl, Home Assistant) pass unchanged. trustedOrigins are exempt, for a
// reverse proxy that rewrites the Host header on plain HTTP, where browsers send no Sec-Fetch-Site.
// The protection runs before the API token check and is independent of it.
func SetupRoutes(static fs.FS, html fs.FS, trustedOrigins []string) http.Handler {
	protection := http.NewCrossOriginProtection()
	for _, origin := range trustedOrigins {
		if err := protection.AddTrustedOrigin(normalizeOrigin(origin)); err != nil {
			logging.Error("Ignoring invalid trusted origin", "origin", origin, "error", err)
		}
	}
	// fork: UC1026 — a cross-site request that wakes the vehicle is refused like a cross-site POST
	return protection.Handler(refuseCrossSiteWakeup(protection, newRouter(static, html)))
}

// normalizeOrigin turns a configured origin into the form browsers send in the Origin header,
// which is compared verbatim: lowercase, no trailing slash, no default port. Anything it cannot
// parse is returned unchanged so AddTrustedOrigin reports it.
func normalizeOrigin(origin string) string {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(origin), "/"))
	if err != nil || u.Host == "" {
		return origin
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6 literal
	}
	if port := u.Port(); port != "" && !(scheme == "http" && port == "80") && !(scheme == "https" && port == "443") {
		host += ":" + port
	}
	u.Scheme, u.Host = scheme, host
	return u.String()
}

// proxyRoutePrefix is the namespace of the proxy's own routes; keep it in line with
// handlers.proxyAPIVersion (the "api" field of the capabilities).
const proxyRoutePrefix = "/api/proxy/1/"

// proxyRouteNames returns the sorted last path segments of the routes registered under
// proxyRoutePrefix (e.g. "version"). Each such route must end with a unique literal segment.
func proxyRouteNames(router *mux.Router) []string {
	names := []string{}
	_ = router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		template, err := route.GetPathTemplate()
		if err != nil || !strings.HasPrefix(template, proxyRoutePrefix) || len(template) <= len(proxyRoutePrefix) {
			return nil
		}
		names = append(names, path.Base(template))
		return nil
	})
	slices.Sort(names)
	return slices.Compact(names)
}
