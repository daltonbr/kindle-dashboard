package data

import (
	"context"
	"time"
)

// DemoWeather is a WeatherProvider that returns hardcoded, network-free data.
// It is the fixture the weather widgets are developed and tested against, and
// the fallback when no real provider is configured (decision D16).
type DemoWeather struct{}

// Weather returns a demo model anchored to the current wall clock so the
// hourly timeline lines up with "now".
func (DemoWeather) Weather(_ context.Context) (WeatherModel, error) {
	return DemoModel(time.Now()), nil
}

// DemoModel builds a deterministic, realistic-looking WeatherModel anchored to
// ref. Exposed (rather than hidden behind the provider) so tests and previews
// can pin the reference time and get stable output.
func DemoModel(ref time.Time) WeatherModel {
	// Anchor the hourly series to the top of ref's hour so bars align to clock hours.
	hourStart := ref.Truncate(time.Hour)

	// A plausible day: dry morning, a rain band building through the afternoon
	// peaking mid-afternoon, tapering into the evening. Indices are hours from
	// hourStart.
	chances := []int{5, 5, 0, 0, 0, 10, 20, 35, 55, 70, 80, 75, 60, 40, 25, 15, 10, 10, 5, 5, 0, 0, 0, 5}
	amounts := []float64{0, 0, 0, 0, 0, 0, 0.1, 0.3, 0.8, 1.4, 2.1, 1.7, 1.0, 0.5, 0.2, 0.1, 0, 0, 0, 0, 0, 0, 0, 0}
	temps := []float64{12, 11, 11, 10, 10, 11, 12, 13, 14, 14, 13, 13, 12, 12, 13, 14, 14, 13, 12, 12, 11, 11, 10, 10}

	hourly := make([]HourPoint, len(temps))
	for i := range temps {
		hourly[i] = HourPoint{
			Time:         hourStart.Add(time.Duration(i) * time.Hour),
			TempC:        temps[i],
			PrecipChance: chances[i],
			PrecipMM:     amounts[i],
		}
	}

	day0 := ref.Truncate(24 * time.Hour)
	days := []DayOutlook{
		{Date: day0, HighC: 14, LowC: 8, Code: 61, PrecipChance: 80},                    // today: rain
		{Date: day0.Add(24 * time.Hour), HighC: 16, LowC: 9, Code: 3, PrecipChance: 20}, // overcast
		{Date: day0.Add(48 * time.Hour), HighC: 18, LowC: 10, Code: 1, PrecipChance: 5}, // mainly clear
	}

	return WeatherModel{
		Place:      "Demo",
		Now:        Conditions{TempC: 13.4, Code: 61},
		Days:       days,
		Hourly:     hourly,
		ObservedAt: ref,
		FetchedAt:  ref,
	}
}

// DemoCalendar is a CalendarProvider that returns hardcoded, network-free
// events. It is the fixture the calendar widget is developed and tested against,
// and the fallback when no real provider is configured (decision D16).
type DemoCalendar struct{}

// Calendar returns a demo agenda anchored to the current wall clock so the
// upcoming events line up with "now".
func (DemoCalendar) Calendar(_ context.Context) (CalendarModel, error) {
	return DemoCalendarModel(time.Now()), nil
}

// DemoCalendarModel builds a deterministic agenda anchored to ref. Exposed (like
// DemoModel) so tests and previews can pin the reference time and get stable
// output. The fixture deliberately mixes timed and all-day events across today
// and the next few days, plus one already-ended event so Upcoming has something
// to filter.
func DemoCalendarModel(ref time.Time) CalendarModel {
	day := ref.Truncate(24 * time.Hour)
	atToday := func(h, m int) time.Time {
		return time.Date(ref.Year(), ref.Month(), ref.Day(), h, m, 0, 0, ref.Location())
	}

	events := []Event{
		// Already over by mid-morning — exercises the Upcoming filter.
		{Title: "Morning standup", Start: atToday(9, 0), End: atToday(9, 15)},
		{Title: "Dentist", Start: atToday(14, 30), End: atToday(15, 30)},
		{Title: "Pick up groceries", Start: atToday(18, 0), End: atToday(18, 45)},
		{
			Title:  "Bin day",
			Start:  day.Add(24 * time.Hour),
			End:    day.Add(48 * time.Hour),
			AllDay: true,
		},
		{
			Title: "Lunch with Sam",
			Start: day.Add(24*time.Hour + 12*time.Hour),
			End:   day.Add(24*time.Hour + 13*time.Hour),
		},
		{
			Title:  "Weekend trip",
			Start:  day.Add(72 * time.Hour),
			End:    day.Add(120 * time.Hour),
			AllDay: true,
		},
	}

	return CalendarModel{Events: events, FetchedAt: ref}
}

// DemoEnergy returns hardcoded, network-free energy data. It is the fixture the
// energy card is developed and tested against (decision D16).
type DemoEnergy struct{}

// Energy returns a demo summary for the day before the current wall clock.
func (DemoEnergy) Energy(_ context.Context) (EnergyModel, error) {
	return DemoEnergyModel(time.Now()), nil
}

// DemoEnergyModel builds a deterministic summary for the day before ref. The
// numbers are invented, not taken from a real meter.
func DemoEnergyModel(ref time.Time) EnergyModel {
	yesterday := time.Date(ref.Year(), ref.Month(), ref.Day()-1, 0, 0, 0, 0, ref.Location())

	week := func(kwh ...float64) []DayUse {
		days := make([]DayUse, len(kwh))
		for i, v := range kwh {
			days[i] = DayUse{Date: yesterday.AddDate(0, 0, i-len(kwh)+1), KWh: v}
		}
		return days
	}

	return EnergyModel{
		Date: yesterday,
		Electricity: &FuelUse{
			KWh: 12.0, Cost: 4.00, UsualKWh: 13.3,
			Recent: week(11.2, 13.1, 15.4, 12.8, 10.6, 16.9, 12.0),
		},
		Gas: &FuelUse{
			KWh: 35, Cost: 3.50, UsualKWh: 29,
			Recent: week(22, 27, 31, 24, 28, 38, 35),
		},
		FetchedAt: ref,
	}
}
