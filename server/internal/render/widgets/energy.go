package widgets

import (
	"fmt"
	"image"
	"math"
	"time"

	"github.com/daltonbr/kindle-dashboard/server/internal/data"
)

// Energy is the 1×1 "what did the home use yesterday" card: the total cost, then
// one block per fuel with its cost, kWh, last seven days and a comparison with a
// usual day.
type Energy struct {
	M   data.EnergyModel
	Now time.Time
}

func (Energy) Footprint() (cols, rows int) { return 1, 1 }

const (
	// energyRefH is the height this layout is tuned for. It is taller than
	// refCell because the card uses the full height of a portrait cell (308px).
	energyRefH = 300

	// aboutUsualPct is the band treated as "usual": smaller differences are
	// ordinary day-to-day noise.
	aboutUsualPct = 5

	energyDays = 7

	// energyCostW is the width kept for a fuel's cost, left of its bars.
	energyCostW = 120
)

func (w Energy) Render(dst *image.Gray, area image.Rectangle) {
	const pad = 16
	s := min(float64(area.Dy())/energyRefH, 1)
	px := func(v float64) int { return int(v * s) }
	y := func(v float64) int { return area.Min.Y + px(v) }
	left, right := area.Min.X+pad, area.Max.X-pad

	drawAt(dst, face(24*s), "ENERGY", left, y(30), 90)
	hLine(dst, left, right, y(40), 180)

	if w.M.Date.IsZero() {
		drawAt(dst, face(26*s), "Unavailable", left, y(84), 60)
		return
	}
	drawRight(dst, face(22*s), energyDayLabel(w.Now, w.M.Date), right, y(30), 60)

	// Headline: the total, or a plain note when one fuel is missing.
	if total, ok := w.M.TotalCost(); ok {
		drawAt(dst, face(54*s), pounds(total), left, y(88), 0)
	} else {
		drawAt(dst, face(30*s), "No total yet", left, y(80), 60)
	}

	const top, blockH = 100, 100
	for i, f := range []struct {
		name string
		use  *data.FuelUse
	}{{"Electricity", w.M.Electricity}, {"Gas", w.M.Gas}} {
		t := float64(top + i*blockH)
		hLine(dst, left, right, y(t), 220)
		block := image.Rect(left, y(t), right, y(t+blockH))
		w.drawFuel(dst, block, s, f.name, f.use)
	}
}

// drawFuel paints one fuel's block: name and kWh, cost beside the week's bars,
// then the comparison with a usual day.
func (w Energy) drawFuel(dst *image.Gray, block image.Rectangle, s float64, name string, use *data.FuelUse) {
	y := func(v float64) int { return block.Min.Y + int(v*s) }
	left, right := block.Min.X, block.Max.X

	drawAt(dst, face(20*s), name, left, y(21), 60)
	if use == nil {
		drawAt(dst, face(24*s), "No data", left, y(54), 90)
		return
	}
	drawRight(dst, face(20*s), kWh(use.KWh), right, y(21), 60)
	drawAt(dst, face(34*s), pounds(use.Cost), left, y(60), 0)
	if len(use.Recent) > 0 {
		w.drawWeek(dst, image.Rect(left+int(energyCostW*s), y(29), right, y(69)), s, *use)
	}
	if text, ok := vsUsualText(*use); ok {
		drawAt(dst, face(20*s), text, left, y(90), 0)
	}
}

// vsUsualText phrases a fuel's use against a usual day.
func vsUsualText(use data.FuelUse) (text string, ok bool) {
	pct, ok := use.VsUsual()
	switch {
	case !ok:
		return "", false
	case pct <= -aboutUsualPct:
		return fmt.Sprintf("%d%% less than usual", -pct), true
	case pct >= aboutUsualPct:
		return fmt.Sprintf("%d%% more than usual", pct), true
	default:
		return "About as usual", true
	}
}

// drawWeek paints one bar per day for the week ending on the model's date,
// darkest for that day, with a dashed line at the usual level. Bars are placed
// by date, so a day with no reading leaves a gap.
func (w Energy) drawWeek(dst *image.Gray, chart image.Rectangle, s float64, use data.FuelUse) {
	var bars [energyDays]float64
	peak := use.UsualKWh
	for _, d := range use.Recent {
		i := energyDays - 1 - daysBetween(d.Date, w.M.Date)
		if i < 0 || i >= energyDays {
			continue
		}
		bars[i] = d.KWh
		peak = max(peak, d.KWh)
	}

	hLine(dst, chart.Min.X, chart.Max.X, chart.Max.Y, 120)
	if peak <= 0 {
		return
	}
	height := func(v float64) int { return int(math.Round(float64(chart.Dy()) * v / peak)) }

	gap := max(int(4*s), 2)
	slot := float64(chart.Dx()+gap) / energyDays
	for i, v := range bars {
		if v <= 0 {
			continue
		}
		x0 := chart.Min.X + int(float64(i)*slot)
		x1 := chart.Min.X + int(float64(i+1)*slot) - gap
		shade := uint8(175)
		if i == energyDays-1 {
			shade = 40
		}
		fillBar(dst, image.Rect(x0, chart.Max.Y-max(height(v), 1), x1, chart.Max.Y), shade)
	}

	if use.UsualKWh > 0 {
		ly := chart.Max.Y - height(use.UsualKWh)
		for x := chart.Min.X; x < chart.Max.X; x += 8 {
			fillBar(dst, image.Rect(x, ly, min(x+5, chart.Max.X), ly+2), 90)
		}
	}
}

// energyDayLabel names the day the data belongs to. Only the day before now is
// "yesterday"; anything else shows its date.
func energyDayLabel(now, day time.Time) string {
	if daysBetween(day, now) == 1 {
		return "yesterday"
	}
	return day.Format("Mon 2 Jan")
}

// daysBetween counts calendar days from a to b, reading each in its own zone.
// Going through UTC midnights keeps DST changes from skewing the count.
func daysBetween(a, b time.Time) int {
	civil := func(t time.Time) time.Time {
		y, m, d := t.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return int(civil(b).Sub(civil(a)) / (24 * time.Hour))
}

func pounds(v float64) string {
	if v <= -0.005 {
		return fmt.Sprintf("-£%.2f", -v)
	}
	return fmt.Sprintf("£%.2f", math.Abs(v))
}

// kWh drops the decimal from 20 up, where it adds width but no meaning.
func kWh(v float64) string {
	if v >= 20 {
		return fmt.Sprintf("%.0f kWh", v)
	}
	return fmt.Sprintf("%.1f kWh", v)
}
