package fakecar

import (
	"context"
	"time"

	"github.com/teslamotors/vehicle-command/pkg/vehicle"
)

// The Fleet vehicle commands of the superdcat fork that wimaha's fakecar does not simulate. Like
// the real car they are only accepted while it is awake; they record the call and its arguments
// but change no state.
//
// Together with fakecar.go, a *Car satisfies commands.Vehicle (the interface of Send, checked in
// the control package: fakecar cannot import commands, whose tests import fakecar).

func (c *Car) SetPreconditioningMax(ctx context.Context, enabled bool, manualOverride bool) error {
	return c.awakeCommand(ctx, "SetPreconditioningMax", enabled, manualOverride)
}

func (c *Car) SetClimateKeeperMode(ctx context.Context, mode vehicle.ClimateKeeperMode, override bool) error {
	return c.awakeCommand(ctx, "SetClimateKeeperMode", mode, override)
}

func (c *Car) SetCabinOverheatProtection(ctx context.Context, enabled bool, fanOnly bool) error {
	return c.awakeCommand(ctx, "SetCabinOverheatProtection", enabled, fanOnly)
}

func (c *Car) SetCabinOverheatProtectionTemperature(ctx context.Context, level vehicle.Level) error {
	return c.awakeCommand(ctx, "SetCabinOverheatProtectionTemperature", level)
}

func (c *Car) SetBioweaponDefenseMode(ctx context.Context, enabled bool, manualOverride bool) error {
	return c.awakeCommand(ctx, "SetBioweaponDefenseMode", enabled, manualOverride)
}

func (c *Car) SetSeatHeater(ctx context.Context, levels map[vehicle.SeatPosition]vehicle.Level) error {
	return c.awakeCommand(ctx, "SetSeatHeater", levels)
}

func (c *Car) SetSeatCooler(ctx context.Context, level vehicle.Level, seat vehicle.SeatPosition) error {
	return c.awakeCommand(ctx, "SetSeatCooler", level, seat)
}

func (c *Car) AutoSeatAndClimate(ctx context.Context, positions []vehicle.SeatPosition, enabled bool) error {
	return c.awakeCommand(ctx, "AutoSeatAndClimate", positions, enabled)
}

func (c *Car) SetSteeringWheelHeater(ctx context.Context, enabled bool) error {
	return c.awakeCommand(ctx, "SetSteeringWheelHeater", enabled)
}

func (c *Car) VentWindows(ctx context.Context) error {
	return c.awakeCommand(ctx, "VentWindows")
}

func (c *Car) CloseWindows(ctx context.Context) error {
	return c.awakeCommand(ctx, "CloseWindows")
}

func (c *Car) ScheduleCharging(ctx context.Context, enabled bool, timeAfterMidnight time.Duration) error {
	return c.awakeCommand(ctx, "ScheduleCharging", enabled, timeAfterMidnight)
}

func (c *Car) ChargeMaxRange(ctx context.Context) error {
	return c.awakeCommand(ctx, "ChargeMaxRange")
}

func (c *Car) ChargeStandardRange(ctx context.Context) error {
	return c.awakeCommand(ctx, "ChargeStandardRange")
}

func (c *Car) ScheduleSoftwareUpdate(ctx context.Context, delay time.Duration) error {
	return c.awakeCommand(ctx, "ScheduleSoftwareUpdate", delay)
}

func (c *Car) CancelSoftwareUpdate(ctx context.Context) error {
	return c.awakeCommand(ctx, "CancelSoftwareUpdate")
}

func (c *Car) SetVolume(ctx context.Context, volume float32) error {
	return c.awakeCommand(ctx, "SetVolume", volume)
}

func (c *Car) ToggleMediaPlayback(ctx context.Context) error {
	return c.awakeCommand(ctx, "ToggleMediaPlayback")
}

func (c *Car) AddPreconditionSchedule(ctx context.Context, schedule *vehicle.PreconditionSchedule) error {
	return c.awakeCommand(ctx, "AddPreconditionSchedule", schedule)
}

func (c *Car) RemovePreconditionSchedule(ctx context.Context, id uint64) error {
	return c.awakeCommand(ctx, "RemovePreconditionSchedule", id)
}

func (c *Car) ScheduleDeparture(ctx context.Context, departAt, offPeakEndTime time.Duration, preconditioning, offpeak vehicle.ChargingPolicy) error {
	return c.awakeCommand(ctx, "ScheduleDeparture", departAt, offPeakEndTime, preconditioning, offpeak)
}

func (c *Car) ClearScheduledDeparture(ctx context.Context) error {
	return c.awakeCommand(ctx, "ClearScheduledDeparture")
}
