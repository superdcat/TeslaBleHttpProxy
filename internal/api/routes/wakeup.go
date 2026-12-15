package routes

// Cross-site wake-up (superdcat fork, UC1026). The cross-origin protection of net/http lets GET,
// HEAD and OPTIONS through, since they are not supposed to change anything. But
// GET /api/1/vehicles/{vin}/vehicle_data?wakeup=true wakes the vehicle: a page of another site
// could trigger it with the browser of someone on the local network. That one request is held
// to the rule of the state-changing methods.
//
// Limit: a browser sends Sec-Fetch-Site only to a potentially trustworthy URL (HTTPS or
// localhost) and Origin only on a CORS request. On a proxy at http://<address>:8080, a GET in
// no-cors mode (an img element, a navigation) carries neither and is not recognized. The
// protection reduces the risk; apiToken is the actual protection.

import (
	"net/http"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/handlers"
)

// vehicleDataTemplate is the path template of the route that reads the parameter wakeup.
const vehicleDataTemplate = "/api/1/vehicles/{vin}/vehicle_data"

// refuseCrossSiteWakeup answers like the protection answers a cross-site POST (same code, same
// body) to a request that wakes the vehicle and that the protection would refuse had it been a
// POST; every other request goes to router unchanged. It runs before the API token check, so
// that the answer does not depend on the token.
func refuseCrossSiteWakeup(protection *http.CrossOriginProtection, router *mux.Router) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wakesVehicle(router, r) {
			if err := protection.Check(asStateChanging(r)); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
		}
		router.ServeHTTP(w, r)
	})
}

// wakesVehicle reports whether r is a GET of the route vehicle_data that asks for a wake-up. The
// router is only read: the route is matched the way ServeHTTP matches it. A path that mux
// redirects to its canonical form does not match here and is checked again on the redirect.
func wakesVehicle(router *mux.Router, r *http.Request) bool {
	if r.Method != http.MethodGet || !handlers.WakeupRequested(r) {
		return false
	}
	var match mux.RouteMatch
	if !router.Match(r, &match) || match.MatchErr != nil || match.Route == nil {
		return false
	}
	template, err := match.Route.GetPathTemplate()
	return err == nil && template == vehicleDataTemplate
}

// asStateChanging returns a shallow copy of r as a POST; r is left untouched.
func asStateChanging(r *http.Request) *http.Request {
	c := *r
	c.Method = http.MethodPost
	return &c
}
