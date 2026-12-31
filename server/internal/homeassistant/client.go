// Package homeassistant is a small read-only Home Assistant client: sensor
// states over the REST API and long-term statistics over the WebSocket API.
//
// Statistics go through the WebSocket because the REST route to them, the
// recorder.get_statistics action, needs an administrator's token. The WebSocket
// command works for any user (decision D23).
package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maxBody caps how much of a response is read into memory.
const maxBody = 8 << 20

// Client talks to one Home Assistant instance. Its errors can be
// logged: they leave out the token and the entity IDs, which contain meter
// numbers. A connection error can still name the host.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

// NewClient builds a Client for a base URL such as http://homeassistant.local:8123.
// Callers bound each request through its context: an http.Client timeout would
// make the WebSocket connection unwritable.
func NewClient(baseURL, token string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("home assistant URL must look like http://host:8123")
	}
	return &Client{base: u, token: token, http: &http.Client{}}, nil
}

// Reading is a numeric sensor state.
type Reading struct {
	Value     float64
	LastReset time.Time // start of the period Value covers
}

// ErrNoReading means the sensor exists but has no usable value right now, for
// example while it is "unknown" or "unavailable".
var ErrNoReading = errors.New("home assistant: sensor has no reading")

// Sensor reads the current state of a sensor that totals a period.
func (c *Client) Sensor(ctx context.Context, entityID string) (Reading, error) {
	resp, err := c.get(ctx, "/api/states/"+url.PathEscape(entityID), nil)
	if err != nil {
		return Reading{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Reading{}, fmt.Errorf("home assistant: read sensor: status %d", resp.StatusCode)
	}

	var body struct {
		State      string `json:"state"`
		Attributes struct {
			LastReset string `json:"last_reset"`
		} `json:"attributes"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		return Reading{}, fmt.Errorf("home assistant: decode sensor: %w", err)
	}

	value, err := strconv.ParseFloat(body.State, 64)
	if err != nil {
		return Reading{}, ErrNoReading
	}
	reset, err := time.Parse(time.RFC3339, body.Attributes.LastReset)
	if err != nil {
		return Reading{}, ErrNoReading // without its day, the value can't be used
	}
	return Reading{Value: value, LastReset: reset}, nil
}

// DayTotal is how much a statistic grew over one day.
type DayTotal struct {
	Start time.Time
	Total float64
}

// DailyTotals returns the per-day growth of each statistic since start, oldest
// first. Days are Home Assistant's local days; days with no data are absent.
func (c *Client) DailyTotals(ctx context.Context, statisticIDs []string, start time.Time) (map[string][]DayTotal, error) {
	conn, err := c.dial(ctx, "/api/websocket")
	if err != nil {
		return nil, err
	}
	defer conn.close()

	if err := conn.authenticate(c.token); err != nil {
		return nil, err
	}
	if err := conn.writeJSON(map[string]any{
		"id":            1,
		"type":          "recorder/statistics_during_period",
		"start_time":    start.Format(time.RFC3339),
		"statistic_ids": statisticIDs,
		"period":        "day",
		"types":         []string{"change"},
	}); err != nil {
		return nil, err
	}

	var msg struct {
		Success bool `json:"success"`
		Error   struct {
			Code string `json:"code"`
		} `json:"error"`
		Result map[string][]struct {
			Start  int64    `json:"start"` // Unix milliseconds
			Change *float64 `json:"change"`
		} `json:"result"`
	}
	if err := conn.readJSON(&msg); err != nil {
		return nil, err
	}
	if !msg.Success {
		return nil, fmt.Errorf("home assistant: statistics request failed: %s", msg.Error.Code)
	}

	out := make(map[string][]DayTotal, len(msg.Result))
	for id, rows := range msg.Result {
		for _, r := range rows {
			if r.Change != nil {
				out[id] = append(out[id], DayTotal{Start: time.UnixMilli(r.Start), Total: *r.Change})
			}
		}
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, path string, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.String()+path, nil)
	if err != nil {
		return nil, errors.New("home assistant: build request")
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		// url.Error prints the full URL; keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("home assistant: connect: %w", err)
	}
	return resp, nil
}
