package data

import (
	"context"
	"math"
	"time"
)

// EnergyModel is the render-ready energy summary for one finished day, normally
// yesterday: smart meter data arrives the next day, so that is the latest
// complete one. The zero value means "no data" and renders as unavailable.
type EnergyModel struct {
	// Date is the day the totals belong to. Only its calendar date matters. The
	// widget compares it with the clock, so late data is never shown as yesterday's.
	Date time.Time

	Electricity *FuelUse // nil when the day has no reading for this fuel
	Gas         *FuelUse // nil when the day has no reading for this fuel

	FetchedAt time.Time
}

// FuelUse is one fuel's total for a day, with the history to judge it against.
type FuelUse struct {
	KWh  float64
	Cost float64 // pounds; can be negative on some tariffs

	// UsualKWh is the typical daily use (the average of the 28 days before the
	// model's Date), or 0 when there is not enough history to say.
	UsualKWh float64

	// Recent holds daily totals for the week ending on the model's Date, oldest
	// first. Days with no reading are left out rather than reported as zero.
	Recent []DayUse
}

// DayUse is one day's total for one fuel.
type DayUse struct {
	Date time.Time
	KWh  float64
}

// TotalCost is the day's combined cost. ok is false unless both fuels have a
// reading, so a partial sum is never presented as the total.
func (m EnergyModel) TotalCost() (cost float64, ok bool) {
	if m.Electricity == nil || m.Gas == nil {
		return 0, false
	}
	return m.Electricity.Cost + m.Gas.Cost, true
}

// VsUsual is how far the day's use was from usual, in whole percent (negative
// means less). ok is false when the usual level is unknown.
func (f FuelUse) VsUsual() (pct int, ok bool) {
	if f.UsualKWh <= 0 {
		return 0, false
	}
	return int(math.Round((f.KWh/f.UsualKWh - 1) * 100)), true
}

// EnergyProvider produces a render-ready EnergyModel. Like the other providers,
// implementations must be inert without configuration (decision D16).
type EnergyProvider interface {
	Energy(ctx context.Context) (EnergyModel, error)
}
