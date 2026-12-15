package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
)

func TestValidateBody(t *testing.T) {
	tests := []struct {
		command string
		body    map[string]interface{}
		wantErr bool
	}{
		{"set_temps", map[string]interface{}{"driver_temp": 21.0}, false},
		{"set_temps", map[string]interface{}{"driver_temp": 40.0}, true},
		{"set_temps", nil, true},
		{"actuate_trunk", map[string]interface{}{"which_trunk": "rear"}, false},
		{"actuate_trunk", map[string]interface{}{"which_trunk": "side"}, true},
		{"actuate_trunk", nil, true},
		{"set_charging_amps", map[string]interface{}{"charging_amps": 16.0}, false},
		// fork: int32Arg does not trim (UC1003), stricter than wimaha 2.5.0
		{"set_charging_amps", map[string]interface{}{"charging_amps": " 16 "}, true},
		{"set_charging_amps", map[string]interface{}{"charging_amps": "sixteen"}, true},
		{"set_charging_amps", map[string]interface{}{"charging_amps": true}, true},
		{"set_charging_amps", nil, true},
		{"set_charge_limit", map[string]interface{}{"percent": "80"}, false},
		{"set_charge_limit", map[string]interface{}{}, true},
		{"set_sentry_mode", map[string]interface{}{"on": true}, false},
		{"set_sentry_mode", map[string]interface{}{"on": "false"}, false},
		{"set_sentry_mode", map[string]interface{}{"on": "maybe"}, true},
		{"set_sentry_mode", nil, true},
		// commands without a pre-queue check pass through unchanged
		{"door_unlock", nil, false},
	}
	for _, tt := range tests {
		err := ValidateBody(tt.command, tt.body)
		if (err != nil) != tt.wantErr {
			t.Errorf("ValidateBody(%s, %v) err = %v, wantErr %v", tt.command, tt.body, err, tt.wantErr)
		}
	}
}

// Invalid bodies must be rejected before anything is sent to the car, and must not be retried.
func TestInvalidBodyNotRetried(t *testing.T) {
	for _, cmd := range []string{"set_temps", "actuate_trunk"} {
		command := &Command{Command: cmd, Body: map[string]interface{}{}}
		car := fakecar.New(testVin)
		retry, err := command.Send(context.Background(), car)
		if err == nil {
			t.Errorf("%s with empty body: expected error", cmd)
		}
		if retry {
			t.Errorf("%s with empty body: shouldRetry = true, want false", cmd)
		}
		if len(car.Calls()) != 0 {
			t.Errorf("%s with empty body: car got %v, want no call", cmd, car.Methods())
		}
	}
}

// Body errors must be InvalidInputError, so ExecuteCommand reports them and keeps the connection.
// fork: the checks are those of the registry (ValidateBody), not wimaha's parseTemps/parseWhichTrunk.
func TestParseErrorsAreInvalidInput(t *testing.T) {
	var bad *InvalidInputError
	err := ValidateBody("set_temps", map[string]interface{}{"driver_temp": 40.0})
	if !errors.As(err, &bad) || !errors.Is(err, ErrInvalidBody) {
		t.Errorf("set_temps error %v is not an InvalidInputError", err)
	}
	err = ValidateBody("actuate_trunk", map[string]interface{}{"which_trunk": "side"})
	if !errors.As(err, &bad) || !errors.Is(err, ErrInvalidBody) {
		t.Errorf("actuate_trunk error %v is not an InvalidInputError", err)
	}
	var nr *NotRetriedError
	if !errors.As(notRetried("x %d", 1), &nr) {
		t.Errorf("notRetried() is not a NotRetriedError")
	}
}
