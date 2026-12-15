package handlers

// VIN and URL data validation (superdcat fork, UC1025). The routes that take a VIN are served
// without authentication unless apiToken is set: a VIN that cannot belong to a vehicle is
// refused before any BLE scan or queue, and neither it nor any other data of the URL is echoed
// back unbounded in a reason or in a log line.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

const (
	// vinFormMessage is the message of the dashboard forms for a VIN that is not valid
	// (the text of RefreshStatus).
	vinFormMessage = "A VIN has 17 characters (letters and digits, no I, O or Q)."
	// maxEchoedRunes bounds the text taken from the URL that a reason echoes.
	maxEchoedRunes = 64
	// maxLoggedURLRunes bounds the path and the query of a URL in a log line.
	maxLoggedURLRunes = 256
	// invalidVINPath stands for the path of a request whose VIN is invalid, outside any route.
	invalidVINPath = "(invalid VIN)"
)

// vinProblem describes what makes vin invalid, without quoting any of it, or returns "" if vin is
// valid (17 characters, letters and digits except I, O and Q; the check digit is not verified).
func vinProblem(vin string) string {
	if vinPattern.MatchString(vin) {
		return ""
	}
	if n := utf8.RuneCountInString(vin); n != 17 {
		return fmt.Sprintf("%d characters instead of 17", n)
	}
	for i, r := range []rune(vin) {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' && r != 'I' && r != 'O' && r != 'Q') {
			return fmt.Sprintf("character %d is not allowed", i+1)
		}
	}
	return "character 0 is not allowed" // not reachable: vinPattern is exactly this test
}

// invalidVINReason is the reason of a request for a VIN that is not valid. It starts like the one
// of a vehicle out of range, which the clients already handle.
func invalidVINReason(problem string) string {
	return "Vehicle is not in range: invalid VIN (" + problem + ")"
}

// logInvalidVIN records a refused VIN without the VIN.
func logInvalidVIN(r *http.Request, handler, problem string) {
	logging.Error("Invalid VIN, vehicle not contacted", "Handler", handler, "Problem", problem, "Client", r.RemoteAddr)
}

// boundedText returns s for a reason or a log line: the characters that cannot be printed become
// "?" and what follows the first maxEchoedRunes characters is cut. Printable text of that length
// is returned unchanged.
func boundedText(s string) string {
	return boundRunes(s, maxEchoedRunes)
}

func boundRunes(s string, limit int) string {
	var b strings.Builder
	count := 0
	for i := 0; i < len(s); {
		if count == limit {
			b.WriteString("…(truncated)")
			break
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size <= 1) || !unicode.IsPrint(r) {
			b.WriteByte('?')
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
		count++
	}
	return b.String()
}

// requestURL is the URL of the request for the log: a copy, bounded. For a request whose VIN is
// invalid, the path is the route template, never the VIN.
func requestURL(r *http.Request) *url.URL {
	u := url.URL{}
	if r.URL != nil {
		u = *r.URL
	}
	if vin, ok := mux.Vars(r)["vin"]; ok && vinProblem(vin) != "" {
		u.Path, u.RawPath = invalidVINPath, ""
		if route := mux.CurrentRoute(r); route != nil {
			if template, err := route.GetPathTemplate(); err == nil {
				u.Path = template
			}
		}
	}
	if path := boundRunes(u.Path, maxLoggedURLRunes); path != u.Path {
		u.Path, u.RawPath = path, ""
	}
	u.RawQuery = boundRunes(u.RawQuery, maxLoggedURLRunes)
	return &u
}
