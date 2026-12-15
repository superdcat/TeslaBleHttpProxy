// Choice of the Bluetooth adapter and its reopening after the loop gave it back.
//
// btAdapter is adapted from Lenart12/TeslaBleHttpProxy (commit feadd14), Copyright Lenart12 and
// contributors, Apache License 2.0: validated, and opened at startup only when set.
// releaseAdapterWhenIdle is the mechanism of wimaha 2.5.0 (the command loop gives the adapter back
// when its queue is empty, under bleMu); the superdcat fork only adds acquireAdapter, which
// reopens the configured adapter (btAdapter) before every scan, because the SDK reopens the
// default one after CloseAdapter. Both options are off unless their variable is set.

package control

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/teslamotors/vehicle-command/pkg/connector/ble"
	"github.com/wimaha/TeslaBleHttpProxy/config"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

// Boundaries of the SDK and the clock, replaced in tests (no adapter, no waiting).
var (
	initAdapterWithID = ble.InitAdapterWithID
	closeAdapter      = ble.CloseAdapter
)

// adapterOptionsActive reports whether btAdapter or releaseAdapterWhenIdle is set. Without
// either, the SDK opens the default adapter by itself, as in 2.3.0.
func adapterOptionsActive() bool {
	return config.AppConfig != nil && (config.AppConfig.BTAdapter != "" || config.AppConfig.ReleaseAdapterWhenIdle)
}

// SetupAdapter validates btAdapter and opens that adapter at startup, so that an unknown adapter
// stops the proxy at once. It does nothing when btAdapter is empty.
func SetupAdapter() error {
	if config.AppConfig == nil || config.AppConfig.BTAdapter == "" {
		return nil
	}
	id, err := config.ParseBTAdapter(config.AppConfig.BTAdapter)
	if err != nil {
		return err
	}
	if err := initAdapterWithID(id); err != nil {
		hint := ""
		if strings.Contains(err.Error(), "operation not permitted") {
			hint = fmt.Sprintf("; grant this application CAP_NET_ADMIN: sudo setcap 'cap_net_admin=eip' \"$(which %s)\"", os.Args[0])
		}
		return fmt.Errorf("Bluetooth adapter %q (btAdapter) cannot be opened: %w; check its name with \"btmgmt info\" or \"hciconfig -a\", or leave btAdapter empty to use the default adapter%s", id, err, hint)
	}
	// With releaseAdapterWhenIdle the command loop gives it back as soon as its queue is empty.
	logging.Info("Bluetooth adapter opened", "btAdapter", id)
	return nil
}

// acquireAdapter (re)opens the configured adapter before a scan. It does nothing, and calls no
// SDK function, when neither option is set. Call it with bleMu held, before the scan: the SDK
// reopens the default adapter after the loop gave the adapter back, not btAdapter.
func acquireAdapter() error {
	if !adapterOptionsActive() {
		return nil
	}
	return initAdapterWithID(config.AppConfig.BTAdapter)
}

// newConnectionContexts returns the context of the connection hold and the one that bounds the
// first command. With a hold shorter than firstBudget the first command keeps firstBudget, so a
// slow command is not cut and handed back again and again; otherwise both are the same context.
func newConnectionContexts(hold, firstBudget time.Duration) (connectionCtx, firstCommandCtx context.Context, cancel context.CancelFunc) {
	connectionCtx, cancelConnection := context.WithTimeout(context.Background(), hold)
	if hold >= firstBudget {
		return connectionCtx, connectionCtx, cancelConnection
	}
	firstCommandCtx, cancelFirst := context.WithTimeout(context.Background(), firstBudget)
	return connectionCtx, firstCommandCtx, func() {
		cancelFirst()
		cancelConnection()
	}
}
