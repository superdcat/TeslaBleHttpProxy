package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/routes"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
	"github.com/wimaha/TeslaBleHttpProxy/internal/tesla/commands"
)

// Tests of the fork on top of the wimaha 2.5.0 queue (UC1024): the Fleet registry reaches the
// simulated car, a full queue answers at once, the key routes read their role from the form.

// fleetFakeCarCases gives each command of the registry a valid body and the fakecar method it
// must reach, exactly once.
var fleetFakeCarCases = map[string]struct{ body, method string }{
	"auto_conditioning_start":              {"", "ClimateOn"},
	"auto_conditioning_stop":               {"", "ClimateOff"},
	"charge_port_door_open":                {"", "ChargePortOpen"},
	"charge_port_door_close":               {"", "ChargePortClose"},
	"flash_lights":                         {"", "FlashLights"},
	"wake_up":                              {"", "Wakeup"},
	"honk_horn":                            {"", "HonkHorn"},
	"door_lock":                            {"", "Lock"},
	"door_unlock":                          {"", "Unlock"},
	"set_sentry_mode":                      {`{"on":true}`, "SetSentryMode"},
	"charge_start":                         {"", "ChargeStart"},
	"charge_stop":                          {"", "ChargeStop"},
	"set_charging_amps":                    {`{"charging_amps":12}`, "SetChargingAmps"},
	"set_charge_limit":                     {`{"percent":80}`, "ChangeChargeLimit"},
	"set_temps":                            {`{"driver_temp":21,"passenger_temp":21}`, "ChangeClimateTemp"},
	"set_preconditioning_max":              {`{"on":true}`, "SetPreconditioningMax"},
	"set_climate_keeper_mode":              {`{"climate_keeper_mode":1}`, "SetClimateKeeperMode"},
	"set_cabin_overheat_protection":        {`{"on":true}`, "SetCabinOverheatProtection"},
	"set_cop_temp":                         {`{"cop_temp":1}`, "SetCabinOverheatProtectionTemperature"},
	"set_bioweapon_mode":                   {`{"on":true}`, "SetBioweaponDefenseMode"},
	"remote_seat_heater_request":           {`{"heater":0,"level":1}`, "SetSeatHeater"},
	"remote_seat_cooler_request":           {`{"seat_position":1,"seat_cooler_level":1}`, "SetSeatCooler"},
	"remote_auto_seat_climate_request":     {`{"auto_seat_position":1,"auto_climate_on":true}`, "AutoSeatAndClimate"},
	"remote_steering_wheel_heater_request": {`{"on":true}`, "SetSteeringWheelHeater"},
	"actuate_trunk":                        {`{"which_trunk":"rear"}`, "ActuateTrunk"},
	"window_control":                       {`{"command":"vent"}`, "VentWindows"},
	"add_charge_schedule":                  {`{"days_of_week":"Monday","lat":52.5,"lon":13.4,"enabled":true,"start_enabled":true,"start_time":120}`, "AddChargeSchedule"},
	"remove_charge_schedule":               {`{"id":3}`, "RemoveChargeSchedule"},
	"set_scheduled_charging":               {`{"enable":true,"time":120}`, "ScheduleCharging"},
	"charge_max_range":                     {"", "ChargeMaxRange"},
	"charge_standard":                      {"", "ChargeStandardRange"},
	"schedule_software_update":             {`{"offset_sec":60}`, "ScheduleSoftwareUpdate"},
	"cancel_software_update":               {"", "CancelSoftwareUpdate"},
	"adjust_volume":                        {`{"volume":5}`, "SetVolume"},
	"media_toggle_playback":                {"", "ToggleMediaPlayback"},
	"add_precondition_schedule":            {`{"days_of_week":"all","precondition_time":60,"enabled":true,"lat":1,"lon":2}`, "AddPreconditionSchedule"},
	"remove_precondition_schedule":         {`{"id":3}`, "RemovePreconditionSchedule"},
	"set_scheduled_departure":              {`{"enable":true,"departure_time":450}`, "ScheduleDeparture"},
}

// Every command of the registry, with a valid body, goes HTTP -> queue -> simulated car and
// reaches its fakecar method once (the car was built for wimaha's commands only; the others are
// recorded by fleet_commands.go).
func TestFleetCommandsReachFakeCar(t *testing.T) {
	for _, name := range commands.FleetCommandNames() {
		if _, ok := fleetFakeCarCases[name]; !ok {
			t.Errorf("command %q of the registry has no case in fleetFakeCarCases", name)
		}
	}
	for name := range fleetFakeCarCases {
		if !commands.IsSupportedCommand(name) {
			t.Errorf("case %q is not a command of the registry", name)
		}
	}
	for name, tc := range fleetFakeCarCases {
		t.Run(name, func(t *testing.T) {
			vin := newVin()
			p := startProxy(t, vin)

			code, resp := p.do("POST", "/api/1/vehicles/"+vin+"/command/"+name+"?wait=true", tc.body)

			wantStatus(t, code, resp, http.StatusOK)
			if !resp.Result {
				t.Errorf("response = %+v, want result true", resp)
			}
			if n := p.car.Count(tc.method); n != 1 {
				t.Errorf("%s reached the car %d times, want 1 (calls %v)", tc.method, n, p.car.Methods())
			}
		})
	}
}

// fullQueue returns a proxy whose loop is stuck connecting (the dial blocks until the test ends)
// with the 50 places of its queue taken, so the next command finds the queue full.
func fullQueue(t *testing.T) (server *httptest.Server, vin string) {
	t.Helper()
	config.AppConfig = &config.Config{VehicleDataCacheTime: 60}
	vin = newVin()
	release := make(chan struct{})
	bc := control.New(fakecar.PrivateKey(), func(ctx context.Context, _ string) (control.Car, bool, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, false, errors.New("not reachable")
	})
	bc.Timing = control.Timing{LoopDelay: time.Millisecond, RetryDelay: time.Millisecond, ConnectionTimeout: time.Second}
	loopDone := make(chan struct{})
	go func() { defer close(loopDone); bc.Loop() }()
	previous := control.Replace(bc)
	server = httptest.NewServer(routes.SetupRoutes(fstest.MapFS{}, fstest.MapFS{}, nil))
	t.Cleanup(func() {
		close(release)
		server.Close()
		control.Replace(previous)
		stopLoop(t, bc, loopDone)
	})

	// The first command is taken by the loop, which then blocks in the dial; fifty more fill the queue.
	post := func() {
		res, err := http.Post(server.URL+"/api/1/vehicles/"+vin+"/command/flash_lights", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	post()
	deadline := time.Now().Add(3 * time.Second)
	for bc.QueueLength() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the loop never took the first command")
		}
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < 50; i++ {
		post()
	}
	if n := bc.QueueLength(); n != 50 {
		t.Fatalf("queue length %d, want 50", n)
	}
	return server, vin
}

// D-1024-01: a full queue is answered at once with 503 and the reason of wimaha 2.5.0, with
// wait=true as with wait=false (never a false success).
func TestQueueFullAnswersAtOnce(t *testing.T) {
	const reason = "command queue is full, the vehicle is not reachable at the moment"
	for _, query := range []string{"", "?wait=true"} {
		t.Run("flash_lights"+query, func(t *testing.T) {
			server, vin := fullQueue(t)
			p := &proxy{t: t, server: server}

			begin := time.Now()
			code, resp := p.do("POST", "/api/1/vehicles/"+vin+"/command/flash_lights"+query, "")

			wantStatus(t, code, resp, http.StatusServiceUnavailable)
			if resp.Result || resp.Reason != reason {
				t.Errorf("response = %+v, want result false and reason %q", resp, reason)
			}
			if elapsed := time.Since(begin); elapsed > 2*time.Second {
				t.Errorf("answered after %v, want at once", elapsed)
			}
		})
	}
}

// Amendment 2 of UC1024 (D-1024-06): the key routes take POST only and read their role from the
// form body. Generating and removing the owner key must not fall back on charging_manager nor
// answer "role required".
func TestHTTPKeyRoutesReadRoleFromForm(t *testing.T) {
	p := startProxy(t, newVin())
	t.Chdir(t.TempDir())
	t.Cleanup(control.CloseBleControl) // gen_keys starts a loop with the new key; runs before startProxy's cleanup
	form := url.Values{"role": {"owner"}}.Encode()
	headers := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	ownerKey := filepath.Join("key", "owner", "private.pem")
	managerKey := filepath.Join("key", "charging_manager", "private.pem")
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }

	if code, _ := p.raw("POST", "/gen_keys", form, headers); code != http.StatusSeeOther {
		t.Fatalf("POST /gen_keys: status %d, want 303", code)
	}
	if !exists(ownerKey) || exists(managerKey) {
		t.Fatalf("after gen_keys role=owner: owner key %t, charging_manager key %t; want true, false", exists(ownerKey), exists(managerKey))
	}

	if code, _ := p.raw("POST", "/remove_keys", form, headers); code != http.StatusSeeOther {
		t.Fatalf("POST /remove_keys: status %d, want 303", code)
	}
	if exists(ownerKey) {
		t.Error("remove_keys role=owner left the owner key")
	}
}

// The dashboard of the proxy posts its key forms: a GET form would be a CSRF on a plain link.
func TestDashboardKeyFormsArePost(t *testing.T) {
	html, err := os.ReadFile("../../../html/dashboard.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(html)), `method="get"`) {
		t.Error(`html/dashboard.html still has a method="GET" form`)
	}
}
