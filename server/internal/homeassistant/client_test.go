package homeassistant

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testToken = "test-token"

func newTestClient(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL+"/", testToken)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestNewClient_rejectsBadURL(t *testing.T) {
	for _, u := range []string{"", "homeassistant.local:8123", "ftp://host", "http://"} {
		if _, err := NewClient(u, testToken); err == nil {
			t.Errorf("NewClient(%q) accepted a bad URL", u)
		}
	}
}

func TestSensor(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		switch r.URL.Path {
		case "/api/states/sensor.ok":
			_, _ = io.WriteString(w, `{"state":"12.5","attributes":{"last_reset":"2026-06-13T00:00:00+01:00"}}`)
		case "/api/states/sensor.unavailable":
			_, _ = io.WriteString(w, `{"state":"unavailable","attributes":{}}`)
		case "/api/states/sensor.undated":
			_, _ = io.WriteString(w, `{"state":"12.5","attributes":{}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	ctx := testContext(t)

	got, err := c.Sensor(ctx, "sensor.ok")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 6, 12, 23, 0, 0, 0, time.UTC); got.Value != 12.5 || !got.LastReset.Equal(want) {
		t.Errorf("Sensor = %+v, want 12.5 from %v", got, want)
	}
	for _, id := range []string{"sensor.unavailable", "sensor.undated"} {
		if _, err := c.Sensor(ctx, id); !errors.Is(err, ErrNoReading) {
			t.Errorf("%s: err = %v, want ErrNoReading", id, err)
		}
	}
	if _, err := c.Sensor(ctx, "sensor.missing"); err == nil || errors.Is(err, ErrNoReading) {
		t.Errorf("missing sensor: err = %v, want a status error", err)
	}
}

// Entity IDs contain meter numbers, so no error may carry them or the token.
func TestErrors_hideURL(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c, err := NewClient(srv.URL, testToken)
	if err != nil {
		t.Fatal(err)
	}
	_, notFound := c.Sensor(testContext(t), "sensor.secret_meter")
	srv.Close()
	_, refused := c.Sensor(testContext(t), "sensor.secret_meter")
	_, wsRefused := c.DailyTotals(testContext(t), []string{"x:secret_meter"}, time.Now())

	for name, err := range map[string]error{"not found": notFound, "refused": refused, "ws refused": wsRefused} {
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		for _, secret := range []string{"secret_meter", testToken, "http://"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: error leaks %q: %v", name, secret, err)
			}
		}
	}
}

// fakeSocket is the server end of a WebSocket, just enough to script replies.
type fakeSocket struct {
	t  *testing.T
	rw *bufio.ReadWriter
}

func (s fakeSocket) send(first byte, payload string) {
	b := []byte{first}
	if n := len(payload); n < 126 {
		b = append(b, byte(n))
	} else {
		b = binary.BigEndian.AppendUint16(append(b, 126), uint16(n))
	}
	_, _ = s.rw.Write(append(b, payload...))
	_ = s.rw.Flush()
}

func (s fakeSocket) receive() (op byte, payload []byte) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(s.rw, head); err != nil {
		return 0, nil
	}
	if head[1]&maskBit == 0 {
		s.t.Error("client frame is not masked")
	}
	n := int(head[1] & 0x7F)
	if n == 126 {
		ext := make([]byte, 2)
		_, _ = io.ReadFull(s.rw, ext)
		n = int(binary.BigEndian.Uint16(ext))
	}
	rest := make([]byte, 4+n)
	_, _ = io.ReadFull(s.rw, rest)
	for i := range n {
		rest[4+i] ^= rest[i%4]
	}
	return head[0] & 0x0F, rest[4:]
}

func socketHandler(t *testing.T, script func(fakeSocket)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
			acceptKey(r.Header.Get("Sec-WebSocket-Key")) + "\r\n\r\n")
		_ = rw.Flush()
		script(fakeSocket{t, rw})
	})
}

func TestDailyTotals(t *testing.T) {
	start := time.Date(2026, 6, 12, 0, 0, 0, 0, time.UTC)
	c := newTestClient(t, socketHandler(t, func(s fakeSocket) {
		s.send(finBit|opText, `{"type":"auth_required"}`)
		if _, b := s.receive(); !strings.Contains(string(b), testToken) {
			t.Error("client did not send its token")
		}
		s.send(finBit|opText, `{"type":"auth_ok"}`)

		_, b := s.receive()
		var req map[string]any
		if err := json.Unmarshal(b, &req); err != nil {
			t.Errorf("request is not JSON: %v", err)
		}
		if req["type"] != "recorder/statistics_during_period" || req["period"] != "day" || req["start_time"] != "2026-06-12T00:00:00Z" {
			t.Errorf("request = %v", req)
		}
		if ids, types := fmt.Sprint(req["statistic_ids"]), fmt.Sprint(req["types"]); ids != "[x:a]" || types != "[change]" {
			t.Errorf("statistic_ids = %s, types = %s, want [x:a] and [change]", ids, types)
		}

		// A ping in the middle of a fragmented reply: both are allowed.
		s.send(finBit|opPing, "hi")
		if op, b := s.receive(); op != opPong || string(b) != "hi" {
			t.Errorf("ping answered with op %d, %q", op, b)
		}
		s.send(opText, `{"id":1,"success":true,"result":{"x:a":[{"start":1781222400000,"change":9.5},`)
		s.send(finBit|opPing, "")
		s.receive()
		s.send(finBit|opContinuation, `{"start":1781308800000,"change":null},{"start":1781395200000,"change":12}]}}`)
		s.receive() // close
	}))

	got, err := c.DailyTotals(testContext(t), []string{"x:a"}, start)
	if err != nil {
		t.Fatal(err)
	}
	days := got["x:a"]
	if len(days) != 2 || days[0].Total != 9.5 || days[1].Total != 12 || !days[0].Start.Equal(start) {
		t.Errorf("DailyTotals = %+v", days)
	}
}

func TestDailyTotals_failures(t *testing.T) {
	cases := map[string]http.Handler{
		"no websocket": http.NotFoundHandler(),
		"bad token": socketHandler(t, func(s fakeSocket) {
			s.send(finBit|opText, `{"type":"auth_required"}`)
			s.receive()
			s.send(finBit|opText, `{"type":"auth_invalid"}`)
		}),
		"command error": socketHandler(t, func(s fakeSocket) {
			s.send(finBit|opText, `{"type":"auth_required"}`)
			s.receive()
			s.send(finBit|opText, `{"type":"auth_ok"}`)
			s.receive()
			s.send(finBit|opText, `{"id":1,"success":false,"error":{"code":"invalid_format"}}`)
		}),
		"server closes": socketHandler(t, func(s fakeSocket) { s.send(finBit|opClose, "") }),
	}
	for name, h := range cases {
		if _, err := newTestClient(t, h).DailyTotals(testContext(t), []string{"x:a"}, time.Now()); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// A server that accepts the socket and then says nothing must not hang us.
func TestDailyTotals_honoursContext(t *testing.T) {
	release := make(chan struct{})
	c := newTestClient(t, socketHandler(t, func(fakeSocket) { <-release }))
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, err := c.DailyTotals(ctx, []string{"x:a"}, time.Now()); err == nil {
		t.Error("expected an error")
	}
	if d := time.Since(begin); d > 2*time.Second {
		t.Errorf("took %v to give up", d)
	}
}
