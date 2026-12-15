package fakecar_test

import (
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/control"
	"github.com/wimaha/TeslaBleHttpProxy/internal/ble/fakecar"
	"github.com/wimaha/TeslaBleHttpProxy/internal/tesla/commands"
)

// The simulated car satisfies the interface of Send and the one of the command loop. This
// cannot be asserted in package fakecar itself, which the tests of commands and control import.
var (
	_ commands.Vehicle = (*fakecar.Car)(nil)
	_ control.Car      = (*fakecar.Car)(nil)
)
