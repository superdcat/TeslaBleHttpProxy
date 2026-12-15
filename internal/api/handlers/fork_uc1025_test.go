package handlers_test

// UC1025 AC3, end to end: HTTP server of the proxy -> router -> handler -> BLE queue -> simulated car.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/routes"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
)

// startServerProxy is startProxy behind routes.NewServer, as main does.
func startServerProxy(t *testing.T, vin string) (*httptest.Server, *fakecar.Car) {
	t.Helper()
	config.AppConfig = &config.Config{VehicleDataCacheTime: 60}
	car := fakecar.New(vin)
	bc := control.New(fakecar.PrivateKey(), func(ctx context.Context, vin string) (control.Car, bool, error) {
		c, retry, err := car.Dial(ctx, vin)
		if err != nil {
			return nil, retry, err
		}
		return c, false, nil
	})
	bc.Timing = control.Timing{LoopDelay: time.Millisecond, RetryDelay: time.Millisecond, ConnectionTimeout: 200 * time.Millisecond}
	loopDone := make(chan struct{})
	go func() { defer close(loopDone); bc.Loop() }()
	previous := control.Replace(bc)

	server := httptest.NewUnstartedServer(nil)
	configured := routes.NewServer("", routes.SetupRoutes(fstest.MapFS{}, os.DirFS("../../.."), nil))
	server.Config.Handler = configured.Handler
	server.Start()
	t.Cleanup(func() {
		server.Close()
		control.Replace(previous)
		stopLoop(t, bc, loopDone)
	})
	return server, car
}

func postBody(t *testing.T, url string, body []byte) (int, models.Response) {
	t.Helper()
	res, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var ret models.Ret
	if err := json.NewDecoder(res.Body).Decode(&ret); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, ret.Response
}

func TestServerRefusesLargeCommandBody(t *testing.T) {
	vin := newVin()
	server, car := startServerProxy(t, vin)
	base := server.URL + "/api/1/vehicles/" + vin + "/command/"

	large := []byte(`{"charging_amps":16,"pad":"` + strings.Repeat("x", 100<<10) + `"}`)
	for _, query := range []string{"?wait=true", ""} {
		code, resp := postBody(t, base+"set_charging_amps"+query, large)
		if code != http.StatusServiceUnavailable || resp.Result || resp.Reason != "invalid request body: larger than 65536 bytes" {
			t.Errorf("100 KiB%s: %d %+v", query, code, resp)
		}
	}
	code, resp := postBody(t, base+"door_unlock?wait=true", bytes.Repeat([]byte("x"), 100<<10))
	if code != http.StatusServiceUnavailable || resp.Result {
		t.Errorf("100 KiB without body command: %d %+v", code, resp)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := car.Calls(); len(calls) != 0 {
		t.Fatalf("the car received %v, want nothing", calls)
	}

	code, resp = postBody(t, base+"set_charging_amps?wait=true", []byte(`{"charging_amps": 9}`))
	if code != http.StatusOK || !resp.Result {
		t.Fatalf("normal body: %d %+v", code, resp)
	}
	car.Do(func(c *fakecar.Car) {
		if c.ChargingAmps != 9 {
			t.Errorf("car charging amps = %d, want 9", c.ChargingAmps)
		}
	})
}
