package creatio

// A minimal RFC 6455 client: enough to send one text message to Creatio's message channel.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	pageSocketGUID       = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	pageSocketMaxMessage = 1 << 20

	pageSocketContinuation = 0x0
	pageSocketText         = 0x1
	pageSocketBinary       = 0x2
	pageSocketCloseFrame   = 0x8
	pageSocketPing         = 0x9
	pageSocketPong         = 0xA
)

type pageSocket struct {
	conn io.ReadWriteCloser
	read *bufio.Reader
	stop func() bool
}

// dialPageSocket opens a WebSocket at an http(s) address. The end of ctx closes the connection.
func dialPageSocket(ctx context.Context, client *http.Client, target *url.URL, cookies []*http.Cookie) (*pageSocket, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce[:])
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Version", "13")
	request.Header.Set("Sec-WebSocket-Key", key)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, transportError{err}
	}
	accept := sha1.Sum([]byte(key + pageSocketGUID))
	conn, writable := response.Body.(io.ReadWriteCloser)
	if response.StatusCode != http.StatusSwitchingProtocols || !writable ||
		!strings.EqualFold(response.Header.Get("Upgrade"), "websocket") ||
		response.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(accept[:]) {
		response.Body.Close()
		return nil, fmt.Errorf("the server refused the WebSocket connection with HTTP %d", response.StatusCode)
	}
	return &pageSocket{conn: conn, read: bufio.NewReader(conn), stop: context.AfterFunc(ctx, func() { conn.Close() })}, nil
}

func (s *pageSocket) Close() error {
	s.stop()
	return s.conn.Close()
}

func (s *pageSocket) writeText(payload []byte) error { return s.writeFrame(pageSocketText, payload) }

// writeFrame sends one final frame; a client masks everything it sends.
func (s *pageSocket) writeFrame(opcode byte, payload []byte) error {
	frame := []byte{0x80 | opcode}
	switch length := len(payload); {
	case length < 126:
		frame = append(frame, 0x80|byte(length))
	case length <= 0xffff:
		frame = binary.BigEndian.AppendUint16(append(frame, 0x80|126), uint16(length))
	default:
		frame = binary.BigEndian.AppendUint64(append(frame, 0x80|127), uint64(length))
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	frame = append(frame, mask[:]...)
	for index, value := range payload {
		frame = append(frame, value^mask[index%4])
	}
	_, err := s.conn.Write(frame)
	return err
}

func (s *pageSocket) readFrame() (final bool, opcode byte, payload []byte, err error) {
	var head [2]byte
	if _, err = io.ReadFull(s.read, head[:]); err != nil {
		return
	}
	length := uint64(head[1] & 0x7f)
	switch length {
	case 126:
		var extended [2]byte
		_, err = io.ReadFull(s.read, extended[:])
		length = uint64(binary.BigEndian.Uint16(extended[:]))
	case 127:
		var extended [8]byte
		_, err = io.ReadFull(s.read, extended[:])
		length = binary.BigEndian.Uint64(extended[:])
	}
	if err != nil {
		return
	}
	if head[1]&0x80 != 0 || length > pageSocketMaxMessage {
		return false, 0, nil, errors.New("the server sent an unusable WebSocket frame")
	}
	payload = make([]byte, length)
	_, err = io.ReadFull(s.read, payload)
	return head[0]&0x80 != 0, head[0] & 0x0f, payload, err
}

// readMessage returns the next data message and answers pings on the way.
func (s *pageSocket) readMessage() ([]byte, error) {
	var message []byte
	for {
		final, opcode, payload, err := s.readFrame()
		if err != nil {
			return nil, err
		}
		switch opcode {
		case pageSocketPing:
			if err := s.writeFrame(pageSocketPong, payload); err != nil {
				return nil, err
			}
		case pageSocketPong:
		case pageSocketCloseFrame:
			return nil, io.EOF
		case pageSocketText, pageSocketBinary, pageSocketContinuation:
			if len(message)+len(payload) > pageSocketMaxMessage {
				return nil, errors.New("the server sent an oversized WebSocket message")
			}
			if message = append(message, payload...); final {
				return message, nil
			}
		default:
			return nil, errors.New("the server sent an unknown WebSocket frame")
		}
	}
}

// closeNormally sends the closing handshake and waits for the server's, so the message sent before it is read.
func (s *pageSocket) closeNormally() error {
	if err := s.writeFrame(pageSocketCloseFrame, append(binary.BigEndian.AppendUint16(nil, 1000), "done"...)); err != nil {
		return err
	}
	for {
		if _, err := s.readMessage(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}
