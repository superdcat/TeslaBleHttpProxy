package handlers

import "net/http"

// WakeupRequested reports whether the request asks to wake the vehicle: the query parameter
// wakeup is exactly "true" (the rule of 2.3.0; "TRUE" or "1" do not wake). It is the only place
// of this rule: VehicleData uses it, and the cross-site protection of the routes package asks
// the same question before the router runs (superdcat fork, UC1026).
func WakeupRequested(r *http.Request) bool {
	return r.URL.Query().Get("wakeup") == "true"
}
