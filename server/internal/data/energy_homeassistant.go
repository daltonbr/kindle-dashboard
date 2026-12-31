package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/daltonbr/kindle-dashboard/server/internal/homeassistant"
)

const (
	recentDays = 7
	usualDays  = 28

	// minUsualDays is how much history "usual" needs before it means anything,
	// for example after a meter change: one full week.
	minUsualDays = 7
)

// energySource is the part of homeassistant.Client this adapter needs, so tests
// can use a fake.
type energySource interface {
	Sensor(ctx context.Context, entityID string) (homeassistant.Reading, error)
	DailyTotals(ctx context.Context, statisticIDs []string, start time.Time) (map[string][]homeassistant.DayTotal, error)
}

// HomeAssistantEnergy reads energy use from the Octopus Energy integration for
// Home Assistant (decision D23). The day's totals come from its sensors, whose
// cost includes the standing charge; the daily history comes from its long-term
// statistics.
type HomeAssistantEnergy struct {
	src              energySource
	electricity, gas octopusMeter
	loc              *time.Location
	ttl              time.Duration
	now              func() time.Time // injectable for tests

	mu        sync.Mutex
	last      EnergyModel // the latest result shown
	fetchedAt time.Time   // when last was fetched, or zero if it is incomplete
}

// octopusMeter holds the three IDs the integration derives from one meter.
type octopusMeter struct {
	consumption, cost, statistic string
}

// NewHomeAssistantEnergy builds the provider from the entity IDs of the two
// "previous accumulative consumption" sensors in kWh. loc is the zone whose
// calendar days the totals are labelled with.
func NewHomeAssistantEnergy(src *homeassistant.Client, electricityEntity, gasEntity string, loc *time.Location, ttl time.Duration) (*HomeAssistantEnergy, error) {
	electricity, err := newOctopusMeter(electricityEntity, "electricity", "_consumption")
	if err != nil {
		return nil, err
	}
	gas, err := newOctopusMeter(gasEntity, "gas", "_consumption_kwh")
	if err != nil {
		return nil, err
	}
	return &HomeAssistantEnergy{src: src, electricity: electricity, gas: gas, loc: loc, ttl: ttl, now: time.Now}, nil
}

// newOctopusMeter derives a meter's cost sensor and statistic from its
// consumption sensor. The error leaves out the entity ID: it holds meter numbers.
func newOctopusMeter(entity, fuel, suffix string) (octopusMeter, error) {
	const domain = "sensor.octopus_energy_"
	stem, ok := strings.CutSuffix(entity, "_previous_accumulative"+suffix)
	if !ok || !strings.HasPrefix(stem, domain+fuel+"_") {
		return octopusMeter{}, fmt.Errorf("%s entity must look like %s%s_<serial>_<meter>_previous_accumulative%s", fuel, domain, fuel, suffix)
	}
	return octopusMeter{
		consumption: entity,
		cost:        stem + "_previous_accumulative_cost",
		statistic:   "octopus_energy:" + strings.TrimPrefix(entity, domain),
	}, nil
}

// Energy returns the latest finished day. The new day's electricity usually
// arrives an hour or more before its gas, so while an update is incomplete the
// previous complete day is kept. A model always carries its own date, so
// keeping one never passes old data off as new.
func (h *HomeAssistantEnergy) Energy(ctx context.Context) (EnergyModel, error) {
	// Holding the lock while fetching makes concurrent callers share one fetch.
	h.mu.Lock()
	defer h.mu.Unlock()

	if !h.fetchedAt.IsZero() && h.now().Sub(h.fetchedAt) < h.ttl {
		return h.last, nil
	}

	m, complete, err := h.fetch(ctx)
	switch {
	case err != nil && h.last.Date.IsZero():
		return EnergyModel{}, err
	case err != nil:
		slog.Warn("energy refresh failed, keeping the last result", "err", err)
		return h.last, nil
	case complete:
		h.last, h.fetchedAt = m, m.FetchedAt
		return m, nil
	case !h.fetchedAt.IsZero() && !h.last.Date.Before(m.Date.AddDate(0, 0, -1)):
		return h.last, nil
	default:
		// No recent complete day to hold on to: show what there is. Leaving
		// fetchedAt zero makes the next request look for the missing part.
		h.last, h.fetchedAt = m, time.Time{}
		return m, nil
	}
}

// fetch builds a model from Home Assistant. complete is false when a fuel or
// the history is missing.
func (h *HomeAssistantEnergy) fetch(ctx context.Context) (m EnergyModel, complete bool, err error) {
	electricity, electricityDay, err := h.dayTotals(ctx, h.electricity)
	if err != nil {
		return EnergyModel{}, false, fmt.Errorf("electricity: %w", err)
	}
	gas, gasDay, err := h.dayTotals(ctx, h.gas)
	if err != nil {
		return EnergyModel{}, false, fmt.Errorf("gas: %w", err)
	}

	m = EnergyModel{Date: electricityDay, FetchedAt: h.now()}
	if gasDay.After(m.Date) {
		m.Date = gasDay
	}
	if m.Date.IsZero() {
		return EnergyModel{}, false, errors.New("no meter readings available")
	}
	if electricity != nil && electricityDay.Equal(m.Date) {
		m.Electricity = electricity
	}
	if gas != nil && gasDay.Equal(m.Date) {
		m.Gas = gas
	}

	days, err := h.src.DailyTotals(ctx, []string{h.electricity.statistic, h.gas.statistic}, m.Date.AddDate(0, 0, -usualDays))
	if err != nil {
		slog.Warn("energy history unavailable", "err", err)
		return m, false, nil
	}
	if len(days[h.electricity.statistic]) == 0 || len(days[h.gas.statistic]) == 0 {
		// Normal for a brand new meter, otherwise a sign of renamed entities.
		slog.Warn("energy history is empty for at least one fuel")
	}
	h.addHistory(m.Electricity, m.Date, days[h.electricity.statistic])
	h.addHistory(m.Gas, m.Date, days[h.gas.statistic])
	return m, m.Electricity != nil && m.Gas != nil, nil
}

// dayTotals reads one meter's kWh and cost and the day they cover. It returns
// nil when either has no reading or they cover different days, which happens
// briefly while the integration updates them one after the other.
func (h *HomeAssistantEnergy) dayTotals(ctx context.Context, meter octopusMeter) (*FuelUse, time.Time, error) {
	kwh, err := h.src.Sensor(ctx, meter.consumption)
	if errors.Is(err, homeassistant.ErrNoReading) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	cost, err := h.src.Sensor(ctx, meter.cost)
	if errors.Is(err, homeassistant.ErrNoReading) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}

	day := h.dayOf(kwh.LastReset)
	if !day.Equal(h.dayOf(cost.LastReset)) {
		return nil, time.Time{}, nil
	}
	return &FuelUse{KWh: kwh.Value, Cost: cost.Value}, day, nil
}

// addHistory fills a fuel's recent days and usual level from its daily totals.
// The usual level leaves out date itself, so a day is not compared with itself.
func (h *HomeAssistantEnergy) addHistory(use *FuelUse, date time.Time, days []homeassistant.DayTotal) {
	if use == nil {
		return
	}
	usualFrom, recentFrom := date.AddDate(0, 0, -usualDays), date.AddDate(0, 0, 1-recentDays)
	var sum float64
	var n int
	for _, d := range days {
		day := h.dayOf(d.Start)
		if day.Before(usualFrom) || !day.Before(date) {
			continue
		}
		sum += d.Total
		n++
		if !day.Before(recentFrom) {
			use.Recent = append(use.Recent, DayUse{Date: day, KWh: d.Total})
		}
	}
	use.Recent = append(use.Recent, DayUse{Date: date, KWh: use.KWh})
	if n >= minUsualDays {
		use.UsualKWh = sum / float64(n)
	}
}

// dayOf is midnight at the start of t's calendar day in the display zone.
func (h *HomeAssistantEnergy) dayOf(t time.Time) time.Time {
	y, m, d := t.In(h.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, h.loc)
}
