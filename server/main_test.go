package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daltonbr/kindle-dashboard/server/internal/data"
	"github.com/daltonbr/kindle-dashboard/server/internal/render"
)

func TestHealthcheck(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	downSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	defer downSrv.Close()

	cases := []struct {
		name string
		url  string
		want int
	}{
		{"healthy 200", okSrv.URL, 0},
		{"unhealthy 503", downSrv.URL, 1},
		{"connection refused", "http://127.0.0.1:0/healthz", 1},
		{"bad url", "http://%zz", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := healthcheck(c.url, time.Second); got != c.want {
				t.Errorf("healthcheck(%q) = %d, want %d", c.url, got, c.want)
			}
		})
	}
}

// Without settings the energy card is off; with only some of them the server
// must say which are missing rather than start without the card.
func TestBuildEnergyProvider_config(t *testing.T) {
	for _, n := range []string{"ENERGY_PROVIDER", "HOMEASSISTANT_URL", "HOMEASSISTANT_TOKEN", "ENERGY_ELECTRICITY_ENTITY", "ENERGY_GAS_ENTITY", "ENERGY_TTL"} {
		t.Setenv(n, "")
	}
	if p, err := buildEnergyProvider(time.UTC); p != nil || err != nil {
		t.Errorf("unconfigured = %v, %v, want nil, nil", p, err)
	}

	t.Setenv("HOMEASSISTANT_URL", "http://homeassistant.example:8123")
	t.Setenv("HOMEASSISTANT_TOKEN", "test-token")
	_, err := buildEnergyProvider(time.UTC)
	if err == nil || !strings.Contains(err.Error(), "ENERGY_GAS_ENTITY") || strings.Contains(err.Error(), "test-token") {
		t.Errorf("partial config error = %v, want it to name the missing variables only", err)
	}

	t.Setenv("ENERGY_ELECTRICITY_ENTITY", "sensor.octopus_energy_electricity_00a0000000_1000000000000_previous_accumulative_consumption")
	t.Setenv("ENERGY_GAS_ENTITY", "sensor.octopus_energy_gas_00b0000000_2000000000_previous_accumulative_consumption_kwh")
	if p, err := buildEnergyProvider(time.UTC); p == nil || err != nil {
		t.Errorf("full config = %v, %v, want a provider", p, err)
	}
}

type weatherFunc func(context.Context) (data.WeatherModel, error)

func (f weatherFunc) Weather(ctx context.Context) (data.WeatherModel, error) { return f(ctx) }

type energyFunc func(context.Context) (data.EnergyModel, error)

func (f energyFunc) Energy(ctx context.Context) (data.EnergyModel, error) { return f(ctx) }

// energyCell requests a dashboard and returns the pixels of the bottom-left cell.
func energyCell(t *testing.T, w data.WeatherProvider, e data.EnergyProvider) []byte {
	t.Helper()
	rec := httptest.NewRecorder()
	makeDashboardHandler(w, nil, e, render.Portrait, time.UTC)(rec, httptest.NewRequest(http.MethodGet, "/dashboard.png", nil))
	img, err := png.Decode(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	return cropEnergyCell(img.(*image.Gray))
}

func cropEnergyCell(img *image.Gray) []byte {
	cell := render.NewGrid(render.Portrait, 2, 2).CellRect(0, 1, 1, 1)
	var out []byte
	for y := cell.Min.Y; y < cell.Max.Y; y++ {
		out = append(out, img.Pix[img.PixOffset(cell.Min.X, y):img.PixOffset(cell.Max.X, y)]...)
	}
	return out
}

// A configured but failing energy source keeps its card, marked unavailable. It
// must not quietly turn back into the today weather card.
func TestDashboardHandler_energyUnavailable(t *testing.T) {
	model := data.DemoModel(time.Date(2026, 6, 14, 8, 0, 0, 0, time.UTC))
	weather := weatherFunc(func(context.Context) (data.WeatherModel, error) { return model, nil })
	failing := energyFunc(func(context.Context) (data.EnergyModel, error) { return data.EnergyModel{}, errors.New("down") })

	want := cropEnergyCell(render.Dashboard(&model, render.Options{RainInFooter: true, Energy: &data.EnergyModel{}}))
	if !bytes.Equal(energyCell(t, weather, failing), want) {
		t.Error("failing energy source did not render as unavailable")
	}
	today := cropEnergyCell(render.Dashboard(&model, render.Options{RainInFooter: true}))
	if !bytes.Equal(energyCell(t, weather, nil), today) {
		t.Error("unconfigured energy did not leave the today card in place")
	}
}

// Weather here only answers once energy has been asked, so this fails if a slow
// weather source can hold energy up.
func TestDashboardHandler_energyDoesNotWaitForWeather(t *testing.T) {
	asked := make(chan struct{})
	weather := weatherFunc(func(context.Context) (data.WeatherModel, error) {
		select {
		case <-asked:
		case <-time.After(2 * time.Second):
			t.Error("energy was not fetched while weather was pending")
		}
		return data.WeatherModel{}, errors.New("slow")
	})
	energy := energyFunc(func(context.Context) (data.EnergyModel, error) {
		close(asked)
		return data.DemoEnergyModel(time.Now()), nil
	})
	energyCell(t, weather, energy)
}
