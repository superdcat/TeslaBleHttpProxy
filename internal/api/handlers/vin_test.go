package handlers

// UC1025: a VIN that cannot belong to a vehicle is refused at once, and neither it nor any other
// data of the URL is echoed unbounded.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

func TestVINProblem(t *testing.T) {
	tests := []struct {
		name string
		vin  string
		want string
	}{
		{"valid", "5YJ3E1EA1JF000001", ""},
		{"valid placeholder", testVIN, ""},
		{"empty", "", "0 characters instead of 17"},
		{"short", "ABC", "3 characters instead of 17"},
		{"long", strings.Repeat("A", 300), "300 characters instead of 17"},
		{"lowercase", "5yj3e1ea1jf000001", "character 2 is not allowed"},
		{"letter I", "5YJ3E1EA1JF00000I", "character 17 is not allowed"},
		{"letter O", "O" + strings.Repeat("1", 16), "character 1 is not allowed"},
		{"letter Q", "11111Q" + strings.Repeat("1", 11), "character 6 is not allowed"},
		{"control character", "5YJ3E1EA\x01JF000001", "character 9 is not allowed"},
		{"multibyte counted in characters", strings.Repeat("é", 17), "character 1 is not allowed"},
		{"multibyte of the wrong length", strings.Repeat("é", 10), "10 characters instead of 17"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := vinProblem(tt.vin)
			if got != tt.want {
				t.Errorf("vinProblem(%q) = %q, want %q", tt.vin, got, tt.want)
			}
			if tt.vin != "" && got != "" && strings.Contains(got, tt.vin) {
				t.Errorf("the problem %q quotes the VIN", got)
			}
		})
	}
}

func TestInvalidVINReasonKeepsOutOfRangePrefix(t *testing.T) {
	if got, want := invalidVINReason("3 characters instead of 17"), "Vehicle is not in range: invalid VIN (3 characters instead of 17)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// logForms are the ways in which a text can appear in the console output or in the stored entries.
func logForms(s string) []string {
	j, _ := json.Marshal(s)
	return []string{s, strings.Trim(string(j), `"`), strings.Trim(strconv.Quote(s), `"`)}
}

func containsAny(text string, forms []string) bool {
	for _, f := range forms {
		if strings.Contains(text, f) {
			return true
		}
	}
	return false
}

// AC2: refused before any queue, whatever the route, and the VIN is in neither the reason nor the log.
func TestInvalidVINAnsweredAtOnce(t *testing.T) {
	vins := map[string]string{
		"short":   "ABC",
		"long":    strings.Repeat("A", 300),
		"control": "5YJ3E1EA\x01JF000001",
	}
	problems := map[string]string{
		"short":   "3 characters instead of 17",
		"long":    "300 characters instead of 17",
		"control": "character 9 is not allowed",
	}
	routes := []struct {
		name, method, path string
		notSeen            bool
	}{
		{"body_controller_state", http.MethodGet, "/api/1/vehicles/%s/body_controller_state", false},
		{"vehicle_data", http.MethodGet, "/api/1/vehicles/%s/vehicle_data", false},
		{"command wait=true", http.MethodPost, "/api/1/vehicles/%s/command/flash_lights?wait=true", false},
		{"command wait=false", http.MethodPost, "/api/1/vehicles/%s/command/flash_lights", false},
		{"connection_status", http.MethodGet, "/api/proxy/1/vehicles/%s/connection_status", true},
	}
	useCacheMaxAge(t, 0)
	useQueue(t, func(_ context.Context, command string, vin string, _ map[string]interface{}, _ *models.ApiResponse, _ bool) error {
		t.Errorf("%s queued for %q", command, vin)
		return nil
	})
	out := useDebugLogOutput(t)
	mark := storedLogsMark(t)

	for vname, vin := range vins {
		for _, rt := range routes {
			t.Run(vname+" "+rt.name, func(t *testing.T) {
				begin := time.Now()
				rec := serve(context.Background(), rt.method, strings.Replace(rt.path, "%s", url.PathEscape(vin), 1))
				if elapsed := time.Since(begin); elapsed > 500*time.Millisecond {
					t.Errorf("answered after %v, want at once", elapsed)
				}
				got := decodeEnvelope(t, rec)
				if rt.notSeen {
					if rec.Code != http.StatusOK || !got.Result || got.Reason != "The request was successfully processed." ||
						!strings.Contains(string(got.Response), `"connectable":false`) || !strings.Contains(string(got.Response), `"rssi":null`) {
						t.Errorf("got %d %s, want 200 with the vehicle not seen", rec.Code, rec.Body.String())
					}
				} else if want := invalidVINReason(problems[vname]); rec.Code != http.StatusServiceUnavailable || got.Result || got.Reason != want {
					t.Errorf("got %d %q, want 503 %q", rec.Code, got.Reason, want)
				}
				if containsAny(got.Reason, logForms(vin)) {
					t.Errorf("the reason %q echoes the VIN", got.Reason)
				}
			})
		}
	}

	logs := out.String() + storedLogsSince(t, mark)
	for vname, vin := range vins {
		if containsAny(logs, logForms(vin)) {
			t.Errorf("%s VIN found in the logs", vname)
		}
		if !strings.Contains(logs, problems[vname]) {
			t.Errorf("the problem %q is not in the logs", problems[vname])
		}
	}
}

// The scan of the logs above must bite: a line that does echo the VIN is found.
func TestInvalidVINLogScanBites(t *testing.T) {
	out := useDebugLogOutput(t)
	mark := storedLogsMark(t)
	for _, vin := range []string{"ABC", strings.Repeat("A", 300), "5YJ3E1EA\x01JF000001"} {
		logging.Error("probe", "Vin", vin)
		if logs := out.String() + storedLogsSince(t, mark); !containsAny(logs, logForms(vin)) {
			t.Errorf("a line that echoes %q is not found by the scan", vin)
		}
	}
}

// Without a key, the reason of the key stays the first one, VIN valid or not.
func TestInvalidVINWithoutKeyKeepsKeyReason(t *testing.T) {
	previous := control.Replace(nil)
	t.Cleanup(func() { control.Replace(previous) })
	for _, target := range []struct{ method, path string }{
		{http.MethodGet, "/api/1/vehicles/ABC/body_controller_state"},
		{http.MethodGet, "/api/1/vehicles/ABC/vehicle_data"},
		{http.MethodPost, "/api/1/vehicles/ABC/command/flash_lights?wait=true"},
		{http.MethodGet, "/api/proxy/1/vehicles/ABC/connection_status"},
	} {
		rec := serve(context.Background(), target.method, target.path)
		got := decodeEnvelope(t, rec)
		if rec.Code != http.StatusServiceUnavailable || got.Reason != "BleControl is not initialized. Maybe private.pem is missing." {
			t.Errorf("%s: %d %q", target.path, rec.Code, got.Reason)
		}
	}
}

// A valid VIN is handled and logged as before.
func TestValidVINLoggedAsBefore(t *testing.T) {
	useCacheMaxAge(t, 0)
	useQueue(t, func(_ context.Context, _ string, _ string, _ map[string]interface{}, response *models.ApiResponse, _ bool) error {
		response.Result, response.Response = true, json.RawMessage(`{}`)
		response.Finish()
		return nil
	})
	out := useDebugLogOutput(t)
	rec := serve(context.Background(), http.MethodGet, bcsTarget(testVIN))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(out.String(), "/api/1/vehicles/"+testVIN+"/body_controller_state") || strings.Contains(out.String(), "Invalid VIN") {
		t.Errorf("log of a valid VIN changed:\n%s", out.String())
	}
}

func TestBoundedText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"command name", "set_temps", "set_temps"},
		{"empty", "", ""},
		{"64 printable characters", strings.Repeat("x", 64), strings.Repeat("x", 64)},
		{"64 multibyte characters", strings.Repeat("é", 64), strings.Repeat("é", 64)},
		{"65 characters", strings.Repeat("x", 65), strings.Repeat("x", 64) + "…(truncated)"},
		{"300 characters", strings.Repeat("x", 300), strings.Repeat("x", 64) + "…(truncated)"},
		{"control character", "a\x01b", "a?b"},
		{"line feed", "a\nb", "a?b"},
		{"invalid UTF-8", "a\xffb", "a?b"},
		{"zero-width space", "a​b", "a?b"},
		{"quotes kept", `a"b`, `a"b`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := boundedText(tt.in); got != tt.want {
				t.Errorf("boundedText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// The URL data that a reason or a log line echoes is bounded, apart from the VIN.
func TestURLDataEchoBounded(t *testing.T) {
	useCacheMaxAge(t, 0)
	useQueue(t, func(_ context.Context, command string, _ string, _ map[string]interface{}, _ *models.ApiResponse, _ bool) error {
		t.Errorf("%s queued", command)
		return nil
	})
	long := strings.Repeat("x", 400)
	tests := []struct {
		name, method, target string
		wantReason           string
		wantCommand          string
	}{
		{"unsupported command, printable", http.MethodPost, "/api/1/vehicles/" + testVIN + "/command/frobnicate",
			`The command "frobnicate" is not supported.`, "frobnicate"},
		{"unsupported command, long", http.MethodPost, "/api/1/vehicles/" + testVIN + "/command/" + long,
			`The command "` + strings.Repeat("x", 64) + `…(truncated)" is not supported.`, strings.Repeat("x", 64) + "…(truncated)"},
		{"unsupported command, control characters", http.MethodPost, "/api/1/vehicles/" + testVIN + "/command/a%0Ab%01c",
			`The command "a?b?c" is not supported.`, "a?b?c"},
		{"unsupported endpoint, printable", http.MethodGet, "/api/1/vehicles/" + testVIN + "/vehicle_data?endpoints=__probe",
			`The endpoint "__probe" is not supported.`, "vehicle_data"},
		{"unsupported endpoint, long", http.MethodGet, "/api/1/vehicles/" + testVIN + "/vehicle_data?endpoints=" + long,
			`The endpoint "` + strings.Repeat("x", 64) + `…(truncated)" is not supported.`, "vehicle_data"},
	}
	out := useDebugLogOutput(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(context.Background(), tt.method, tt.target)
			got := decodeEnvelope(t, rec)
			if rec.Code != http.StatusServiceUnavailable || got.Reason != tt.wantReason || got.Command != tt.wantCommand {
				t.Errorf("got %d reason %q command %q\nwant 503 reason %q command %q", rec.Code, got.Reason, got.Command, tt.wantReason, tt.wantCommand)
			}
		})
	}
	if strings.Contains(out.String(), long) {
		t.Error("the 400 characters are in the log")
	}

	// Without a key the request stops at once: the envelope and the log are bounded all the same.
	t.Run("long command without key", func(t *testing.T) {
		previous := control.Replace(nil)
		t.Cleanup(func() { control.Replace(previous) })
		out := useDebugLogOutput(t)
		mark := storedLogsMark(t)
		rec := serve(context.Background(), http.MethodPost, "/api/1/vehicles/"+testVIN+"/command/"+long+"%0A%01")
		got := decodeEnvelope(t, rec)
		if want := strings.Repeat("x", 64) + "…(truncated)"; got.Command != want {
			t.Errorf("command %q, want %q", got.Command, want)
		}
		if strings.Contains(out.String(), long) || strings.Contains(storedLogsSince(t, mark), long) {
			t.Error("the 400 characters are in the log")
		}
	})
}

func TestRequestURL(t *testing.T) {
	var got *url.URL
	router := mux.NewRouter()
	router.HandleFunc("/api/1/vehicles/{vin}/body_controller_state", func(_ http.ResponseWriter, r *http.Request) { got = requestURL(r) })
	long := strings.Repeat("y", 1000)
	tests := []struct {
		name, target string
		wantPath     string
		wantQuery    string
	}{
		{"valid VIN: path as received", "/api/1/vehicles/" + testVIN + "/body_controller_state?a=1", "/api/1/vehicles/" + testVIN + "/body_controller_state", "a=1"},
		{"invalid VIN: route template", "/api/1/vehicles/ABC/body_controller_state", "/api/1/vehicles/{vin}/body_controller_state", ""},
		{"query bounded", "/api/1/vehicles/" + testVIN + "/body_controller_state?q=" + long, "/api/1/vehicles/" + testVIN + "/body_controller_state", "q=" + strings.Repeat("y", maxLoggedURLRunes-2) + "…(truncated)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got = nil
			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tt.target, nil))
			if got == nil || got.Path != tt.wantPath || got.RawQuery != tt.wantQuery {
				t.Errorf("requestURL = %+v, want path %q query %q", got, tt.wantPath, tt.wantQuery)
			}
		})
	}
}
