package control

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/teslamotors/vehicle-command/pkg/connector/ble"
	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/tesla/commands"
)

// fakeAdapter replaces the SDK calls that open and close the adapter.
type fakeAdapter struct {
	inits    []string // ids the adapter was opened with, in order
	closes   int
	initErr  error
	closeErr error
	events   []string // "init", "close" and, for tests that need it, "scan", in order
}

// useFakeAdapter replaces the seams; everything is restored at the end of the test. cfg is the
// configuration in place for the test.
func useFakeAdapter(t *testing.T, cfg *config.Config) *fakeAdapter {
	t.Helper()
	fake := &fakeAdapter{}
	previousInit, previousClose, previousConfig := initAdapterWithID, closeAdapter, config.AppConfig
	t.Cleanup(func() {
		initAdapterWithID, closeAdapter, config.AppConfig = previousInit, previousClose, previousConfig
	})
	config.AppConfig = cfg
	initAdapterWithID = func(id string) error {
		fake.inits = append(fake.inits, id)
		fake.events = append(fake.events, "init")
		return fake.initErr
	}
	closeAdapter = func() error {
		fake.closes++
		fake.events = append(fake.events, "close")
		return fake.closeErr
	}
	return fake
}

func TestSetupAdapter(t *testing.T) {
	absent := errors.New("ble: failed to enable device: can't init hci: can't down device: no such device")
	denied := errors.New("can't down device: operation not permitted")
	tests := []struct {
		name      string
		cfg       *config.Config
		initErr   error
		wantInits []string
		wantErr   []string // parts of the error; nil: no error
	}{
		{name: "no configuration", cfg: nil},
		{name: "btAdapter not set", cfg: &config.Config{}},
		{name: "valid", cfg: &config.Config{BTAdapter: "hci1"}, wantInits: []string{"hci1"}},
		{name: "invalid value", cfg: &config.Config{BTAdapter: "foo"}, wantErr: []string{`"foo"`, "hci0 to hci15"}},
		{name: "adapter absent", cfg: &config.Config{BTAdapter: "hci9"}, initErr: absent,
			wantInits: []string{"hci9"}, wantErr: []string{`"hci9"`, "btmgmt info", "no such device"}},
		{name: "not permitted", cfg: &config.Config{BTAdapter: "hci0"}, initErr: denied,
			wantInits: []string{"hci0"}, wantErr: []string{`"hci0"`, "CAP_NET_ADMIN", "setcap", os.Args[0]}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := useFakeAdapter(t, tt.cfg)
			fake.initErr = tt.initErr
			err := SetupAdapter()
			if !slices.Equal(fake.inits, tt.wantInits) {
				t.Errorf("adapter opened with %v, want %v", fake.inits, tt.wantInits)
			}
			if tt.wantErr == nil {
				if err != nil {
					t.Errorf("error %v, want none", err)
				}
				return
			}
			if err == nil {
				t.Fatal("no error")
			}
			for _, part := range tt.wantErr {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q lacks %q", err, part)
				}
			}
			if tt.initErr != nil && !errors.Is(err, tt.initErr) {
				t.Errorf("error %q does not wrap the cause", err)
			}
			if tt.initErr == absent && strings.Contains(err.Error(), "CAP_NET_ADMIN") {
				t.Errorf("error %q advises CAP_NET_ADMIN for an absent adapter", err)
			}
		})
	}
}

func TestAcquireAdapter(t *testing.T) {
	tests := []struct {
		name      string
		cfg       *config.Config
		wantInits []string
	}{
		{name: "no configuration", cfg: nil},
		{name: "no option: no SDK call", cfg: &config.Config{ConnectionTimeout: 10}},
		{name: "btAdapter", cfg: &config.Config{BTAdapter: "hci1"}, wantInits: []string{"hci1"}},
		{name: "release only: default adapter", cfg: &config.Config{ReleaseAdapterWhenIdle: true}, wantInits: []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := useFakeAdapter(t, tt.cfg)
			if err := acquireAdapter(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(fake.inits, tt.wantInits) {
				t.Errorf("adapter opened with %v, want %v", fake.inits, tt.wantInits)
			}
		})
	}

	t.Run("failure", func(t *testing.T) {
		fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1"})
		fake.initErr = errors.New("boom")
		if err := acquireAdapter(); !errors.Is(err, fake.initErr) {
			t.Errorf("acquireAdapter = %v, want the failure", err)
		}
	})
}

// The adapter is reopened before the scan window of a connection attempt; a failure is classified
// as before (retry, or the CAP_NET_ADMIN advice).
func TestTryConnectAcquiresAdapterFirst(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantRetry bool
		want      string
	}{
		{name: "retried", err: errors.New("boom"), wantRetry: true, want: "failed to connect to vehicle (A): boom"},
		{name: "not permitted", err: errors.New("can't down device: operation not permitted"), wantRetry: false,
			want: "failed to connect to vehicle (A): can't down device: operation not permitted\nTry again after granting this application CAP_NET_ADMIN:\nsudo setcap 'cap_net_admin=eip' \"$(which " + os.Args[0] + ")\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1", ScanTimeout: 5})
			fake.initErr = tt.err
			bc := New(nil, nil) // dials over BLE (bleDial)
			car, retry, err := bc.TryConnectToVehicle(context.Background(), &commands.Command{Command: "flash_lights", Vin: testVIN})
			if car != nil || retry != tt.wantRetry || err == nil || err.Error() != tt.want {
				t.Errorf("TryConnectToVehicle = %v, %t, %v; want retry %t and %q", car, retry, err, tt.wantRetry, tt.want)
			}
			if !slices.Equal(fake.inits, []string{"hci1"}) {
				t.Errorf("adapter opened with %v, want hci1", fake.inits)
			}
		})
	}
}

// fork: D-1024-09. SetupAdapter only opens the adapter: with releaseAdapterWhenIdle the command
// loop gives it back (wimaha 2.5.0 mechanism) as soon as its queue is empty.
func TestSetupAdapterLeavesReleaseToTheLoop(t *testing.T) {
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1", ReleaseAdapterWhenIdle: true})
	if err := SetupAdapter(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fake.events, []string{"init"}) {
		t.Errorf("events %v, want the adapter opened only", fake.events)
	}
}

func TestConnectionStatusAcquiresAdapterBeforeScan(t *testing.T) {
	scanner := useFakeScanner(t)
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1"})
	scanner.beacon = testBeacon()
	scan := scanVehicleBeacon
	scanVehicleBeacon = func(ctx context.Context, vin string) (*ble.ScanResult, error) {
		fake.events = append(fake.events, "scan")
		return scan(ctx, vin)
	}
	bc := newTestQueue()
	response := pushStatus(t, bc, context.Background(), testVIN)
	bc.serveNextCommand(nil)
	assertAnswered(t, response, seenJSON)
	if !slices.Equal(fake.events, []string{"init", "scan"}) {
		t.Errorf("events %v, want the adapter opened before the scan", fake.events)
	}
}

func TestConnectionStatusAdapterFailure(t *testing.T) {
	scanner := useFakeScanner(t)
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1"})
	fake.initErr = errors.New("boom")
	bc := newTestQueue()
	response := pushStatus(t, bc, context.Background(), testVIN)
	bc.serveNextCommand(nil)
	assertFinished(t, response, "failed to scan for vehicle: boom")
	if len(scanner.vins) != 0 {
		t.Errorf("scans %v, want none", scanner.vins)
	}
}

// failingConnect makes the connection attempts open the adapter, as the real one does, then fail
// without retry: the command ends and the queue is served.
func failingConnect(fake *fakeVehicle) {
	fake.connect = func(context.Context) (bool, error) {
		_ = acquireAdapter()
		return false, errors.New("fake: no vehicle")
	}
}

// newReleasingQueue returns a queue of the loop with releaseAdapterWhenIdle, whose release goes
// through the fake adapter.
func newReleasingQueue() *BleControl {
	bc := newTestQueue()
	bc.ReleaseAdapterWhenIdle = true
	bc.releaseAdapter = func() error { return closeAdapter() }
	return bc
}

// fork: D-1024-09. The loop gives the adapter back each time it waits for a command (wimaha 2.5.0
// mechanism, no hold window) and the next scan reopens the configured adapter, not the default one.
func TestIdleReleaseReopensConfiguredAdapter(t *testing.T) {
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1", ReleaseAdapterWhenIdle: true})
	failingConnect(useFakeVehicle(t))
	bc := newReleasingQueue()
	for i := 0; i < 2; i++ {
		_ = bc.PushCommand("flash_lights", testVIN, nil, models.NewApiResponse(context.Background()), true)
	}

	bc.serveNextCommand(nil)
	bc.serveNextCommand(nil)

	if want := []string{"close", "init", "close", "init"}; !slices.Equal(fake.events, want) {
		t.Errorf("events %v, want %v: released when idle, hci1 reopened before each scan", fake.events, want)
	}
	if want := []string{"hci1", "hci1"}; !slices.Equal(fake.inits, want) {
		t.Errorf("adapter opened with %v, want %v", fake.inits, want)
	}
}

// connection_status without connection scans under bleMu and reopens the configured adapter first.
func TestIdleReleaseThenConnectionStatusReopensConfiguredAdapter(t *testing.T) {
	scanner := useFakeScanner(t)
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1", ReleaseAdapterWhenIdle: true})
	scanner.beacon = testBeacon()
	bc := newReleasingQueue()
	response := pushStatus(t, bc, context.Background(), testVIN)

	bc.serveNextCommand(nil)

	assertAnswered(t, response, seenJSON)
	if want := []string{"close", "init"}; !slices.Equal(fake.events, want) {
		t.Errorf("events %v, want %v", fake.events, want)
	}
}

// SendKeysToVehicle opens the connection through bleDial: hci1 is reopened before its scan, and
// the adapter is given back afterwards when releaseAdapterWhenIdle is set.
func TestSendKeysReopensConfiguredAdapter(t *testing.T) {
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1", ReleaseAdapterWhenIdle: true})
	fake.initErr = errors.New("boom")

	err := SendKeysToVehicle(testVIN, "owner")

	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("SendKeysToVehicle error = %v, want the adapter failure", err)
	}
	if want := []string{"init", "close"}; !slices.Equal(fake.events, want) {
		t.Errorf("events %v, want %v: hci1 reopened, then released", fake.events, want)
	}
	if want := []string{"hci1"}; !slices.Equal(fake.inits, want) {
		t.Errorf("adapter opened with %v, want %v", fake.inits, want)
	}
}

func TestReleaseDisabledByDefault(t *testing.T) {
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1"})
	failingConnect(useFakeVehicle(t))
	bc := newTestQueue()
	_ = bc.PushCommand("flash_lights", testVIN, nil, models.NewApiResponse(context.Background()), true)
	bc.serveNextCommand(nil)
	if fake.closes != 0 {
		t.Errorf("adapter closed %d times without releaseAdapterWhenIdle", fake.closes)
	}

	// No option at all: the SDK is never called.
	fake = useFakeAdapter(t, &config.Config{})
	_ = bc.PushCommand("flash_lights", testVIN, nil, models.NewApiResponse(context.Background()), true)
	bc.serveNextCommand(nil)
	if len(fake.events) != 0 {
		t.Errorf("SDK calls %v without any option", fake.events)
	}
}

func TestReleaseFailureIsLogged(t *testing.T) {
	mark := logMark(t)
	fake := useFakeAdapter(t, &config.Config{BTAdapter: "hci1", ReleaseAdapterWhenIdle: true})
	fake.closeErr = errors.New("stop failed")
	failingConnect(useFakeVehicle(t))
	bc := newReleasingQueue()
	_ = bc.PushCommand("flash_lights", testVIN, nil, models.NewApiResponse(context.Background()), true)

	bc.serveNextCommand(nil)

	lines := logsSince(mark, "Failed to release BLE adapter")
	if len(lines) != 1 || lines[0].Level != "warn" || lines[0].Fields["error"] != "stop failed" {
		t.Errorf("release failure lines %v, want one warn line naming the cause", lines)
	}
}

func TestNewConnectionContexts(t *testing.T) {
	const budget = 29 * time.Second
	t.Run("short hold: the first command keeps its budget", func(t *testing.T) {
		connection, first, cancel := newConnectionContexts(10*time.Second, budget)
		connectionDeadline, _ := connection.Deadline()
		firstDeadline, _ := first.Deadline()
		if gap := firstDeadline.Sub(connectionDeadline); gap < 18*time.Second || gap > 20*time.Second {
			t.Errorf("first command deadline is %v after the hold, want about 19s", gap)
		}
		cancel()
		if connection.Err() == nil || first.Err() == nil {
			t.Error("cancel does not end both contexts")
		}
	})
	for _, hold := range []time.Duration{budget, 120 * time.Second} {
		connection, first, cancel := newConnectionContexts(hold, budget)
		if connection != first {
			t.Errorf("hold %v: the first command has its own context", hold)
		}
		deadline, _ := connection.Deadline()
		if until := time.Until(deadline); until < hold-2*time.Second || until > hold {
			t.Errorf("hold %v: deadline in %v", hold, until)
		}
		cancel()
	}
}

// The only timed test: a connection is closed after its hold, with wide bounds (hold 500 ms).
func TestOperateConnectionHold(t *testing.T) {
	fake := useFakeVehicle(t)
	bc := newTestQueue()
	bc.Timing.ConnectionTimeout = 500 * time.Millisecond

	begin := time.Now()
	retry := bc.operateConnection(nil, flashLightsCommand(testVIN))
	elapsed := time.Since(begin)

	if retry != nil {
		t.Errorf("operateConnection returned %+v, want nil", retry)
	}
	if !slices.Equal(fake.sends, []string{"flash_lights"}) {
		t.Errorf("sends %v, want the first command", fake.sends)
	}
	if elapsed < 400*time.Millisecond || elapsed > 5*time.Second {
		t.Errorf("connection closed after %v, want about 500ms", elapsed)
	}
}

// A hold expired during a long command closes the connection; the queued command is not taken.
func TestExpiredHoldLeavesQueuedCommand(t *testing.T) {
	fake := useFakeVehicle(t)
	fake.send = func(context.Context) (bool, error) {
		time.Sleep(50 * time.Millisecond) // the hold (10 ms) is over when the command ends
		return false, nil
	}
	bc := newTestQueue()
	bc.Timing.ConnectionTimeout = 10 * time.Millisecond
	_ = bc.PushCommand("honk_horn", testVIN, nil, nil, true)

	if retry := bc.operateConnection(nil, flashLightsCommand(testVIN)); retry != nil {
		t.Errorf("operateConnection returned %+v, want nil", retry)
	}
	if !slices.Equal(fake.sends, []string{"flash_lights"}) || len(bc.commandStack) != 1 {
		t.Errorf("sends %v, %d queued; want honk_horn left for a new connection", fake.sends, len(bc.commandStack))
	}
}
