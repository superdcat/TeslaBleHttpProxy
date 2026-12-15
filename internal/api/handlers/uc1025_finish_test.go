package handlers

// UC1025 finishing: bounded log of a request body, and the key form of the dashboard.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

// A large request body is summarized in the in-memory log; a normal one stays a JSON object,
// which the plugin parses from /api/logs.
func TestLoggedBodyBounded(t *testing.T) {
	useQueue(t, func(_ context.Context, _ string, _ string, _ map[string]interface{}, _ *models.ApiResponse, _ bool) error {
		return nil
	})
	big := make(map[string]interface{})
	for i := 0; i < 3000; i++ {
		big["key"+strconv.Itoa(i)] = i
	}
	raw, err := json.Marshal(big)
	if err != nil || len(raw) > MaxRequestBody {
		t.Fatalf("test body of %d bytes (error %v) must be accepted", len(raw), err)
	}
	tests := []struct {
		name    string
		body    string
		wantMap bool
	}{
		{"normal body", `{"percent":80}`, true},
		{"64 KiB body", string(raw), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mark := len(logging.GetStorage().GetRecentEntries(logging.MaxLogEntries))
			req := httptest.NewRequest(http.MethodPost, "/api/1/vehicles/"+testVIN+"/command/frobnicate", strings.NewReader(tt.body))
			commandRouter().ServeHTTP(httptest.NewRecorder(), req)
			var found bool
			for _, e := range logging.GetStorage().GetRecentEntries(logging.MaxLogEntries)[mark:] {
				body, ok := e.Fields["Body"]
				if e.Message != "Received HTTP request" || !ok {
					continue
				}
				found = true
				_, isMap := body.(map[string]interface{})
				if isMap != tt.wantMap {
					t.Errorf("Body is %T, want map %t", body, tt.wantMap)
				}
				if text, isText := body.(string); isText && len(text) > 2*maxLoggedBodyRunes {
					t.Errorf("stored Body of %d bytes", len(text))
				}
			}
			if !found {
				t.Error("no request entry with a Body in the log")
			}
		})
	}
}

func postSendKey(form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/send_key", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	SendKey(rec, req)
	return rec
}

// SendKey refuses an invalid VIN before any BLE work, and the role is checked first.
func TestSendKeyInvalidVIN(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, f := range []string{"private.pem", "public.pem"} {
		path := filepath.Join("key", "owner", f)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		form url.Values
		want string
		same bool // want is the exact message; otherwise it must not be the VIN message
	}{
		{"valid role, short VIN", url.Values{"VIN": {"abc"}, "role": {"owner"}}, vinFormMessage, true},
		{"invalid role and VIN", url.Values{"VIN": {"abc"}, "role": {"root"}}, vinFormMessage, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			models.MainMessageStack.PopAll()
			rec := postSendKey(tt.form)
			if rec.Code != http.StatusSeeOther {
				t.Errorf("status %d, want 303", rec.Code)
			}
			messages := models.MainMessageStack.PopAll()
			if len(messages) != 1 {
				t.Fatalf("%d messages, want 1: %v", len(messages), messages)
			}
			if got := messages[0].Message == vinFormMessage; got != tt.same {
				t.Errorf("message %q: VIN message %t, want %t", messages[0].Message, got, tt.same)
			}
			if !tt.same && !strings.Contains(messages[0].Message, "invalid role") {
				t.Errorf("message %q is not the role message", messages[0].Message)
			}
		})
	}
}
