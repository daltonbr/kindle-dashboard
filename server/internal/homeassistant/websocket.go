package homeassistant

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // fixed by the WebSocket handshake (RFC 6455), not used for security
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// wsConn is the small part of RFC 6455 needed for one short request: a client
// that exchanges JSON text messages. It has no compression and no streaming.
type wsConn struct {
	rwc  io.ReadWriteCloser
	r    *bufio.Reader
	stop func() bool // detaches the context watcher
}

const (
	opContinuation = 0x0
	opText         = 0x1
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA

	finBit  = 0x80
	maskBit = 0x80
)

// dial upgrades a GET on path to a WebSocket. The connection closes when ctx ends.
func (c *Client) dial(ctx context.Context, path string) (*wsConn, error) {
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce) // never fails (crypto/rand)
	key := base64.StdEncoding.EncodeToString(nonce)

	resp, err := c.get(ctx, path, http.Header{
		"Connection":            {"Upgrade"},
		"Upgrade":               {"websocket"},
		"Sec-Websocket-Version": {"13"},
		"Sec-Websocket-Key":     {key},
	})
	if err != nil {
		return nil, err
	}
	rwc, ok := resp.Body.(io.ReadWriteCloser)
	if resp.StatusCode != http.StatusSwitchingProtocols || !ok || resp.Header.Get("Sec-WebSocket-Accept") != acceptKey(key) {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("home assistant: websocket upgrade refused: status %d", resp.StatusCode)
	}
	return &wsConn{
		rwc:  rwc,
		r:    bufio.NewReader(rwc),
		stop: context.AfterFunc(ctx, func() { _ = rwc.Close() }),
	}, nil
}

func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // see import
	return base64.StdEncoding.EncodeToString(sum[:])
}

func (c *wsConn) close() {
	c.stop()
	_ = c.writeFrame(opClose, nil)
	_ = c.rwc.Close()
}

// authenticate runs Home Assistant's opening exchange:
// auth_required, then our token, then auth_ok.
func (c *wsConn) authenticate(token string) error {
	var msg struct {
		Type string `json:"type"`
	}
	if err := c.readJSON(&msg); err != nil {
		return err
	}
	if msg.Type != "auth_required" {
		return errors.New("home assistant: unexpected websocket greeting")
	}
	if err := c.writeJSON(map[string]string{"type": "auth", "access_token": token}); err != nil {
		return err
	}
	if err := c.readJSON(&msg); err != nil {
		return err
	}
	if msg.Type != "auth_ok" {
		return errors.New("home assistant: token rejected")
	}
	return nil
}

func (c *wsConn) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("home assistant: encode message: %w", err)
	}
	return c.writeFrame(opText, b)
}

func (c *wsConn) readJSON(v any) error {
	b, err := c.readMessage()
	if err != nil {
		return fmt.Errorf("home assistant: read message: %w", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("home assistant: decode message: %w", err)
	}
	return nil
}

// writeFrame sends one unfragmented frame, masked as clients must.
func (c *wsConn) writeFrame(op byte, payload []byte) error {
	b := []byte{finBit | op}
	switch n := len(payload); {
	case n < 126:
		b = append(b, maskBit|byte(n))
	case n <= 0xFFFF:
		b = binary.BigEndian.AppendUint16(append(b, maskBit|126), uint16(n))
	default:
		b = binary.BigEndian.AppendUint64(append(b, maskBit|127), uint64(n))
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	b = append(b, mask[:]...)
	for i, p := range payload {
		b = append(b, p^mask[i%4])
	}
	if _, err := c.rwc.Write(b); err != nil {
		return fmt.Errorf("home assistant: send message: %w", err)
	}
	return nil
}

// readMessage returns the next text message, joining fragments and answering
// pings on the way.
func (c *wsConn) readMessage() ([]byte, error) {
	var msg []byte
	for {
		var head [2]byte
		if _, err := io.ReadFull(c.r, head[:]); err != nil {
			return nil, err
		}
		op, fin := head[0]&0x0F, head[0]&finBit != 0
		if head[0]&0x70 != 0 || head[1]&maskBit != 0 {
			return nil, errors.New("invalid websocket frame")
		}

		n := uint64(head[1] & 0x7F)
		switch n {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.r, ext[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(c.r, ext[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(ext[:])
		}
		if n > maxBody || uint64(len(msg))+n > maxBody {
			return nil, errors.New("websocket message too large")
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(c.r, payload); err != nil {
			return nil, err
		}

		switch op {
		case opText, opContinuation:
			msg = append(msg, payload...)
			if fin {
				return msg, nil
			}
		case opPing:
			if err := c.writeFrame(opPong, payload); err != nil {
				return nil, err
			}
		case opPong:
		case opClose:
			return nil, errors.New("websocket closed by server")
		default:
			return nil, errors.New("unexpected websocket frame type")
		}
	}
}
