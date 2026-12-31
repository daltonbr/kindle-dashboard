package data

import (
	"testing"
	"time"
)

func TestEnergyModel_TotalCost(t *testing.T) {
	m := EnergyModel{Electricity: &FuelUse{Cost: 4}, Gas: &FuelUse{Cost: 3.5}}
	if got, ok := m.TotalCost(); !ok || got != 7.5 {
		t.Errorf("TotalCost() = %v, %v, want 7.5, true", got, ok)
	}
	m.Gas = nil
	if _, ok := m.TotalCost(); ok {
		t.Error("TotalCost() reported a total with gas missing")
	}
}

func TestFuelUse_VsUsual(t *testing.T) {
	cases := []struct {
		name string
		use  FuelUse
		pct  int
		ok   bool
	}{
		{"less", FuelUse{KWh: 9, UsualKWh: 10}, -10, true},
		{"more", FuelUse{KWh: 12.5, UsualKWh: 10}, 25, true},
		{"no history", FuelUse{KWh: 9}, 0, false},
	}
	for _, c := range cases {
		if pct, ok := c.use.VsUsual(); pct != c.pct || ok != c.ok {
			t.Errorf("%s: VsUsual() = %d, %v, want %d, %v", c.name, pct, ok, c.pct, c.ok)
		}
	}
}

func TestDemoEnergyModel_isYesterday(t *testing.T) {
	m := DemoEnergyModel(time.Date(2026, 3, 1, 0, 30, 0, 0, time.UTC))

	want := time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)
	if !m.Date.Equal(want) {
		t.Errorf("Date = %v, want %v", m.Date, want)
	}
	for name, use := range map[string]*FuelUse{"electricity": m.Electricity, "gas": m.Gas} {
		if len(use.Recent) != 7 {
			t.Fatalf("%s: Recent = %d days, want 7", name, len(use.Recent))
		}
		last := use.Recent[6]
		if !last.Date.Equal(m.Date) || last.KWh != use.KWh {
			t.Errorf("%s: last recent day = %+v, want it to match the headline day", name, last)
		}
	}
}
