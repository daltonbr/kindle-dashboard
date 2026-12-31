package widgets

import (
	"image"
	"testing"
	"time"

	"golang.org/x/image/font"

	"github.com/daltonbr/kindle-dashboard/server/internal/data"
)

var energyNow = time.Date(2026, 6, 14, 8, 54, 0, 0, time.UTC)

func TestEnergyDayLabel(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		now, day time.Time
		want     string
	}{
		{"yesterday", energyNow, time.Date(2026, 6, 13, 0, 0, 0, 0, time.UTC), "yesterday"},
		{"two days old", energyNow, time.Date(2026, 6, 12, 0, 0, 0, 0, time.UTC), "Fri 12 Jun"},
		{"today is not yesterday", energyNow, energyNow, "Sun 14 Jun"},
		// The clocks went forward on 29 March 2026, so that day had 23 hours.
		{"across DST", time.Date(2026, 3, 30, 0, 10, 0, 0, london), time.Date(2026, 3, 29, 0, 0, 0, 0, london), "yesterday"},
	}
	for _, c := range cases {
		if got := energyDayLabel(c.now, c.day); got != c.want {
			t.Errorf("%s: label = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestVsUsualText(t *testing.T) {
	cases := []struct {
		kwh  float64
		want string
	}{
		{90, "10% less than usual"}, {95, "5% less than usual"}, {96, "About as usual"},
		{104, "About as usual"}, {105, "5% more than usual"}, {250, "150% more than usual"},
	}
	for _, c := range cases {
		if got, ok := vsUsualText(data.FuelUse{KWh: c.kwh, UsualKWh: 100}); !ok || got != c.want {
			t.Errorf("%v kWh: text = %q, %v, want %q", c.kwh, got, ok, c.want)
		}
	}
	if _, ok := vsUsualText(data.FuelUse{KWh: 9}); ok {
		t.Error("compared with usual when there is no history")
	}
}

// A two-digit cost must not run into the bars beside it.
func TestEnergy_costFitsBesideBars(t *testing.T) {
	if got := font.MeasureString(face(34), pounds(28.88)).Round(); got > energyCostW-8 {
		t.Errorf("cost is %dpx wide, want at most %d", got, energyCostW-8)
	}
}

func TestEnergyFormats(t *testing.T) {
	for v, want := range map[float64]string{7.5: "£7.50", 0: "£0.00", -0.42: "-£0.42", 12.345: "£12.35"} {
		if got := pounds(v); got != want {
			t.Errorf("pounds(%v) = %q, want %q", v, got, want)
		}
	}
	for v, want := range map[float64]string{12: "12.0 kWh", 35.2: "35 kWh", 120.4: "120 kWh"} {
		if got := kWh(v); got != want {
			t.Errorf("kWh(%v) = %q, want %q", v, got, want)
		}
	}
}

// Every state must draw something, and nothing may leave the card.
func TestEnergy_staysInsideArea(t *testing.T) {
	demo := data.DemoEnergyModel(energyNow)
	with := func(f func(*data.EnergyModel)) data.EnergyModel {
		m := demo
		f(&m)
		return m
	}
	states := map[string]data.EnergyModel{
		"demo":        demo,
		"unavailable": {},
		"no gas":      with(func(m *data.EnergyModel) { m.Gas = nil }),
		"no history": with(func(m *data.EnergyModel) {
			m.Electricity, m.Gas = &data.FuelUse{KWh: 12, Cost: 4}, &data.FuelUse{KWh: 35, Cost: 3.5}
		}),
		"winter": with(func(m *data.EnergyModel) {
			m.Electricity = &data.FuelUse{KWh: 33.4, Cost: 11.20, UsualKWh: 13, Recent: demo.Electricity.Recent}
			m.Gas = &data.FuelUse{KWh: 148, Cost: 12.75, UsualKWh: 60, Recent: demo.Gas.Recent}
		}),
	}
	areas := map[string]image.Rectangle{
		"portrait":  image.Rect(16, 20, 292, 328),
		"landscape": image.Rect(16, 20, 392, 228),
	}
	for sname, m := range states {
		for aname, area := range areas {
			img := image.NewGray(image.Rect(0, 0, 600, 400))
			fillWhite(img)
			Energy{M: m, Now: energyNow}.Render(img, area)
			if !hasInk(img, area) {
				t.Errorf("%s/%s drew no ink", sname, aname)
			}
			fillBar(img, area, 255)
			if hasInk(img, img.Bounds()) {
				t.Errorf("%s/%s drew outside its area", sname, aname)
			}
		}
	}
}
