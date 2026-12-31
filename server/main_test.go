package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
