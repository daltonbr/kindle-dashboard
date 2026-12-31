package data

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daltonbr/kindle-dashboard/server/internal/homeassistant"
)

// Made-up meter numbers in the integration's format.
const (
	testElectricity = "sensor.octopus_energy_electricity_00a0000000_1000000000000_previous_accumulative_consumption"
	testGas         = "sensor.octopus_energy_gas_00b0000000_2000000000_previous_accumulative_consumption_kwh"
)

type fakeHome struct {
	sensors    map[string]homeassistant.Reading // absent means no reading
	days       map[string][]homeassistant.DayTotal
	sensorErr  error
	historyErr error
	reads      int

	// The latest history request.
	askedIDs   []string
	askedStart time.Time
}

func (f *fakeHome) Sensor(_ context.Context, id string) (homeassistant.Reading, error) {
	f.reads++
	if f.sensorErr != nil {
		return homeassistant.Reading{}, f.sensorErr
	}
	r, ok := f.sensors[id]
	if !ok {
		return homeassistant.Reading{}, homeassistant.ErrNoReading
	}
	return r, nil
}

func (f *fakeHome) DailyTotals(_ context.Context, ids []string, start time.Time) (map[string][]homeassistant.DayTotal, error) {
	f.askedIDs, f.askedStart = ids, start
	return f.days, f.historyErr
}

type energyFixture struct {
	*HomeAssistantEnergy
	home  *fakeHome
	clock time.Time
}

// newEnergyFixture has both fuels reporting 13 June 2026 (in summer time, so
// local midnight is 23:00 UTC) and a steady 40 days of history before it.
func newEnergyFixture(t *testing.T) *energyFixture {
	t.Helper()
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewHomeAssistantEnergy(nil, testElectricity, testGas, loc, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f := &energyFixture{
		HomeAssistantEnergy: p,
		home:                &fakeHome{sensors: map[string]homeassistant.Reading{}, days: map[string][]homeassistant.DayTotal{}},
		clock:               time.Date(2026, 6, 14, 22, 0, 0, 0, loc),
	}
	p.src = f.home
	p.now = func() time.Time { return f.clock }

	f.report(p.electricity, 13, 12, 4)
	f.report(p.gas, 13, 35, 3.5)
	for i := -40; i <= 0; i++ {
		start := f.june(13 + i).UTC()
		f.home.days[p.electricity.statistic] = append(f.home.days[p.electricity.statistic], homeassistant.DayTotal{Start: start, Total: 10})
		f.home.days[p.gas.statistic] = append(f.home.days[p.gas.statistic], homeassistant.DayTotal{Start: start, Total: 40})
	}
	return f
}

func (f *energyFixture) june(day int) time.Time {
	return time.Date(2026, 6, day, 0, 0, 0, 0, f.loc)
}

func (f *energyFixture) report(m octopusMeter, day int, kwh, cost float64) {
	f.home.sensors[m.consumption] = homeassistant.Reading{Value: kwh, LastReset: f.june(day).UTC()}
	f.home.sensors[m.cost] = homeassistant.Reading{Value: cost, LastReset: f.june(day).UTC()}
}

func (f *energyFixture) mustEnergy(t *testing.T) EnergyModel {
	t.Helper()
	m, err := f.Energy(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestNewOctopusMeter(t *testing.T) {
	m, err := newOctopusMeter(testGas, "gas", "_consumption_kwh")
	if err != nil {
		t.Fatal(err)
	}
	if want := "sensor.octopus_energy_gas_00b0000000_2000000000_previous_accumulative_cost"; m.cost != want {
		t.Errorf("cost = %q, want %q", m.cost, want)
	}
	if want := "octopus_energy:gas_00b0000000_2000000000_previous_accumulative_consumption_kwh"; m.statistic != want {
		t.Errorf("statistic = %q, want %q", m.statistic, want)
	}

	// The m³ sensor, the wrong fuel and an unrelated sensor are all refused,
	// without repeating the ID in the error.
	for _, id := range []string{strings.Replace(testGas, "_kwh", "_m3", 1), testElectricity, "sensor.other", ""} {
		if _, err := newOctopusMeter(id, "gas", "_consumption_kwh"); err == nil {
			t.Errorf("accepted %q", id)
		} else if strings.Contains(err.Error(), "0000000") {
			t.Errorf("error repeats the meter number: %v", err)
		}
	}
}

func TestHomeAssistantEnergy_completeDay(t *testing.T) {
	f := newEnergyFixture(t)
	// A day with no data must be a gap, not a zero that drags the average down.
	id := f.electricity.statistic
	f.home.days[id] = append(f.home.days[id][:36:36], f.home.days[id][37:]...)

	m := f.mustEnergy(t)

	if !m.Date.Equal(f.june(13)) {
		t.Errorf("Date = %v, want 13 June local", m.Date)
	}
	if want := []string{f.electricity.statistic, f.gas.statistic}; !slices.Equal(f.home.askedIDs, want) {
		t.Errorf("asked for history of %v, want both fuels", f.home.askedIDs)
	}
	if want := f.june(13 - usualDays); !f.home.askedStart.Equal(want) {
		t.Errorf("asked for history from %v, want %v", f.home.askedStart, want)
	}
	if total, ok := m.TotalCost(); !ok || total != 7.5 {
		t.Errorf("TotalCost = %v, %v", total, ok)
	}
	if m.Electricity.UsualKWh != 10 || m.Gas.UsualKWh != 40 {
		t.Errorf("usual = %v and %v, want 10 and 40", m.Electricity.UsualKWh, m.Gas.UsualKWh)
	}
	if len(m.Electricity.Recent) != 6 || len(m.Gas.Recent) != 7 {
		t.Fatalf("recent = %d and %d days, want 6 (one gap) and 7", len(m.Electricity.Recent), len(m.Gas.Recent))
	}
	if first := m.Gas.Recent[0]; !first.Date.Equal(f.june(7)) {
		t.Errorf("first recent day = %v, want 7 June", first.Date)
	}
	if last := m.Gas.Recent[6]; !last.Date.Equal(m.Date) || last.KWh != 35 {
		t.Errorf("last recent day = %+v, want the headline day", last)
	}
}

func TestHomeAssistantEnergy_usualWindow(t *testing.T) {
	f := newEnergyFixture(t)
	id := f.electricity.statistic
	days := f.home.days[id]
	days[len(days)-1].Total = 1000 // the day itself must not count
	days[len(days)-2-usualDays].Total = 1000
	days[len(days)-1-usualDays].Total = 38 // the oldest day that does
	if got := f.mustEnergy(t).Electricity.UsualKWh; math.Abs(got-11) > 1e-9 {
		t.Errorf("usual = %v, want 11", got)
	}

	f = newEnergyFixture(t)
	f.home.days[id] = f.home.days[id][41-minUsualDays:] // six days plus the day itself
	if got := f.mustEnergy(t).Electricity.UsualKWh; got != 0 {
		t.Errorf("usual = %v from six days, want 0", got)
	}
}

// Electricity for a new day arrives before gas. The card keeps the last
// complete day until both are in.
func TestHomeAssistantEnergy_waitsForBothFuels(t *testing.T) {
	f := newEnergyFixture(t)
	f.mustEnergy(t)

	f.clock = f.clock.Add(24 * time.Hour)
	f.report(f.electricity, 14, 15, 5)
	if m := f.mustEnergy(t); !m.Date.Equal(f.june(13)) || m.Gas == nil {
		t.Errorf("with gas pending: date %v, gas %v, want the complete 13 June", m.Date, m.Gas)
	}

	// The wait is not cached: gas shows up on the very next request.
	f.report(f.gas, 14, 30, 3)
	if m := f.mustEnergy(t); !m.Date.Equal(f.june(14)) || m.Gas == nil {
		t.Errorf("with both in: date %v, want 14 June", m.Date)
	}

	// A fuel that stays silent must not freeze the card.
	f.clock = f.clock.Add(48 * time.Hour)
	f.report(f.electricity, 16, 15, 5)
	if m := f.mustEnergy(t); !m.Date.Equal(f.june(16)) || m.Gas != nil {
		t.Errorf("gas silent for days: date %v, gas %v, want 16 June without gas", m.Date, m.Gas)
	}

	// Nor may a later outage send it back to the older complete day.
	f.home.sensorErr = errors.New("down")
	if m := f.mustEnergy(t); !m.Date.Equal(f.june(16)) {
		t.Errorf("outage after a partial day: date %v, want 16 June", m.Date)
	}

	// Once gas is back, the day completes.
	f.home.sensorErr = nil
	f.report(f.gas, 16, 30, 3)
	if m := f.mustEnergy(t); !m.Date.Equal(f.june(16)) || m.Gas == nil {
		t.Errorf("gas back: date %v, gas %v, want a complete 16 June", m.Date, m.Gas)
	}
}

func TestHomeAssistantEnergy_partialWithoutFallback(t *testing.T) {
	f := newEnergyFixture(t)
	f.report(f.electricity, 14, 15, 5)
	m := f.mustEnergy(t)
	if !m.Date.Equal(f.june(14)) || m.Electricity == nil || m.Gas != nil {
		t.Errorf("fresh start with gas pending = %+v, want 14 June without gas", m)
	}

	// Cost still on the previous day: the pair doesn't match, so don't mix them.
	f = newEnergyFixture(t)
	f.home.sensors[f.gas.consumption] = homeassistant.Reading{Value: 30, LastReset: f.june(14)}
	if m := f.mustEnergy(t); m.Gas != nil {
		t.Errorf("gas = %+v, want nil while kWh and cost cover different days", m.Gas)
	}

	f = newEnergyFixture(t)
	f.home.historyErr = errors.New("down")
	if m := f.mustEnergy(t); m.Gas == nil || m.Gas.Recent != nil || m.Gas.UsualKWh != 0 {
		t.Errorf("without history = %+v, want totals only", m.Gas)
	}

	f = newEnergyFixture(t)
	clear(f.home.sensors)
	if _, err := f.Energy(context.Background()); err == nil {
		t.Error("no readings at all should be an error")
	}
}

func TestHomeAssistantEnergy_cacheAndOutage(t *testing.T) {
	f := newEnergyFixture(t)
	f.mustEnergy(t)
	reads := f.home.reads
	f.mustEnergy(t)
	if f.home.reads != reads {
		t.Error("second call within the TTL went to Home Assistant")
	}

	f.clock = f.clock.Add(2 * time.Hour)
	f.home.sensorErr = errors.New("down")
	if m := f.mustEnergy(t); !m.Date.Equal(f.june(13)) {
		t.Errorf("during an outage: date %v, want the last known day", m.Date)
	}

	f = newEnergyFixture(t)
	f.home.sensorErr = errors.New("down")
	if _, err := f.Energy(context.Background()); err == nil {
		t.Error("an outage with nothing cached should be an error")
	}
}
