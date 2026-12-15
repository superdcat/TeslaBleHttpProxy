package routes

// Write deadline of the pages (superdcat fork, UC1026). A client that stops reading a large
// answer (the logs, a file of the dashboard) would keep its connection and its goroutine for
// ever. The server has no WriteTimeout, which would cut a command with wait=true that
// legitimately answers after 90 s; the routes that serve pages get a deadline of their own
// instead, through http.ResponseController. net/http clears it when the request is over, so it
// never reaches the next request of a keep-alive connection.

import (
	"errors"
	"net/http"
	"time"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

// PageWriteTimeout is the time a page or a log is given, from the entry into its handler, to be
// written to the client (an absolute deadline, not one of inactivity).
const PageWriteTimeout = 30 * time.Second

// pageRoutes are the path templates that get the deadline. A closed list: the vehicle routes and
// the forms are not in it (TestWriteDeadlineTableMatchesRouter classifies every route).
var pageRoutes = map[string]bool{
	"/":                         true,
	"/dashboard":                true,
	"/logs":                     true,
	"/api/logs":                 true,
	"/api/logs/stats":           true,
	"/static/":                  true,
	"/api/proxy/1/version":      true,
	"/api/proxy/1/capabilities": true,
	"/api/proxy/1/status":       true,
}

// pageWriteTimeout is read once by newRouter; the tests change it before SetupRoutes.
var pageWriteTimeout = PageWriteTimeout

// limitPageWrite sets the write deadline of the routes of pageRoutes.
func limitPageWrite(timeout time.Duration) mux.MiddlewareFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if pageRoutes[routeTemplate(r)] {
				err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout))
				if err != nil && !errors.Is(err, http.ErrNotSupported) { // a recorder has no connection
					logging.Warn("Cannot set the write deadline", "error", err)
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
