package routes

// The HTTP server of the proxy (superdcat fork, UC1025): delays for a client that is slow to
// send its request, and a bound on every request body.

import (
	"bytes"
	"io"
	"net/http"
	"time"

	"github.com/wimaha/TeslaBleHttpProxy/internal/api/handlers"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

// Delays of the server. There is no WriteTimeout: a command with wait=true may legitimately
// answer after 90 s. The routes that serve pages have a write deadline of their own (pagewrite.go).
const (
	ReadHeaderTimeout = 10 * time.Second  // from the connection (or the previous request) to the end of the headers
	ReadTimeout       = 30 * time.Second  // from the arrival of the request to the end of its body, headers included
	IdleTimeout       = 120 * time.Second // keep-alive connection with no request (longer than the 90 s of Go clients)
)

// MaxHeaderBytes bounds the headers of a request (UC1026). net/http adds 4096 bytes of room for
// the request line, so the effective limit is 64 KiB; above it the answer is 431, before any handler.
const MaxHeaderBytes = 60 << 10

// NewServer returns the server of the proxy for addr, with its delays and the bound on request bodies.
func NewServer(addr string, handler http.Handler) *http.Server {
	return newServer(addr, handler, ReadHeaderTimeout, ReadTimeout, IdleTimeout)
}

func newServer(addr string, handler http.Handler, readHeader, read, idle time.Duration) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           readRequestBody(handler),
		ReadHeaderTimeout: readHeader,
		ReadTimeout:       read,
		IdleTimeout:       idle,
		MaxHeaderBytes:    MaxHeaderBytes, // fork: UC1026
	}
}

// bodyError is the body of a request that could not be read: every read of it gives the error.
type bodyError struct{ err error }

func (b bodyError) Read([]byte) (int, error) { return 0, b.err }
func (b bodyError) Close() error             { return nil }

// readRequestBody reads the whole body of a request, at most handlers.MaxRequestBody bytes, while
// the read delay of the server runs, and hands it to next from memory. A body that is too large
// or too slow reaches next as a body whose reads fail.
//
// ReadTimeout also bounds the background read with which net/http notices that the client hung
// up. Depending on the net/http version, its expiry may cancel the context of the request (not
// observed with Go 1.27, which resets the deadline itself): the deadline is lifted as a
// precaution once the body is read, so that a command waiting for the vehicle for longer than
// ReadTimeout is not cut. After a body that could not be read in full (too large, too slow, or
// shorter than its Content-Length) it is left in place: the server closes the connection, instead
// of reading the rest of the body without a deadline until the client leaves. // fork: UC1026
func readRequestBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		complete := true
		if r.Body != nil && r.Body != http.NoBody {
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, handlers.MaxRequestBody))
			if err != nil {
				complete = false
				r.Body = bodyError{err: err}
			} else {
				r.Body = io.NopCloser(bytes.NewReader(raw))
			}
		}
		if complete {
			if err := http.NewResponseController(w).SetReadDeadline(time.Time{}); err != nil {
				logging.Warn("Cannot lift the read deadline: requests longer than ReadTimeout may be cut", "error", err)
			}
		}
		next.ServeHTTP(w, r)
	})
}
