package handlers

// UC1025 AC3: the body of a command is read in full, bounded, and a body that is too large or
// was not received in full is never executed.

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
)

func postRawCommand(command, query string, body io.Reader) *httptest.ResponseRecorder {
	router := mux.NewRouter()
	router.HandleFunc("/api/1/vehicles/{vin}/command/{command}", Command).Methods("POST")
	req := httptest.NewRequest(http.MethodPost, "/api/1/vehicles/"+testVIN+"/command/"+command+query, body)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// ampsBody is a valid set_charging_amps body of exactly size bytes.
func ampsBody(size int) string {
	const prefix, suffix = `{"charging_amps":16,"pad":"`, `"}`
	return prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset by peer") }

func TestCommandBodyBounded(t *testing.T) {
	const tooLarge = "invalid request body: larger than 65536 bytes"
	tests := []struct {
		name    string
		command string
		body    string
		want    string // reason of a refusal, "" = accepted
	}{
		{"no-body command, 100 KiB", "door_unlock", strings.Repeat("x", 100<<10), tooLarge},
		{"set_charging_amps, 100 KiB", "set_charging_amps", ampsBody(100 << 10), tooLarge},
		{"64 KiB accepted", "set_charging_amps", ampsBody(MaxRequestBody), ""},
		{"64 KiB + 1 refused", "set_charging_amps", ampsBody(MaxRequestBody + 1), tooLarge},
		{"empty JSON object followed by 100 KiB", "door_unlock", "{}" + strings.Repeat(" ", 100<<10), tooLarge},
		{"empty JSON object", "door_unlock", "{}", ""},
	}
	for _, tt := range tests {
		for _, query := range []string{"?wait=true", ""} {
			t.Run(tt.name+" "+query, func(t *testing.T) {
				queued := stubQueue(t, func(r *models.ApiResponse) { r.Result = true })
				rec := postRawCommand(tt.command, query, strings.NewReader(tt.body))
				got := decodeEnvelope(t, rec)
				if tt.want == "" {
					if rec.Code != http.StatusOK || !got.Result || len(*queued) != 1 {
						t.Errorf("got %d %s, queued %d, want accepted", rec.Code, rec.Body.String(), len(*queued))
					}
					return
				}
				if rec.Code != http.StatusServiceUnavailable || got.Result || got.Reason != tt.want {
					t.Errorf("got %d %q, want 503 %q", rec.Code, got.Reason, tt.want)
				}
				if len(*queued) != 0 {
					t.Errorf("%d command(s) queued, want none", len(*queued))
				}
			})
		}
	}
}

func TestCommandBodyReadError(t *testing.T) {
	for _, command := range []string{"door_unlock", "set_charging_amps"} {
		for _, query := range []string{"?wait=true", ""} {
			t.Run(command+query, func(t *testing.T) {
				queued := stubQueue(t, func(r *models.ApiResponse) { r.Result = true })
				body := io.MultiReader(strings.NewReader(`{"charging_`), failingReader{})
				rec := postRawCommand(command, query, body)
				got := decodeEnvelope(t, rec)
				if rec.Code != http.StatusServiceUnavailable || got.Result || got.Reason != "invalid request body: could not be read" {
					t.Errorf("got %d %q", rec.Code, got.Reason)
				}
				if len(*queued) != 0 {
					t.Errorf("%d command(s) queued, want none: what was cut short is never executed", len(*queued))
				}
			})
		}
	}
}
