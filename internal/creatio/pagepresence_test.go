package creatio

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// presenceStand is Creatio's message channel: the application and user info, then a WebSocket or a SignalR hub.
type presenceStand struct {
	info, user string
	received   chan string
	cookies    chan string
}

func newPresenceStand(t *testing.T, info string) (*presenceStand, *Client) {
	t.Helper()
	stand := &presenceStand{info: info, received: make(chan string, 4), cookies: make(chan string, 4),
		user: `{"userInfo":{"id":"u1","contactId":"c1","contactName":"Example User","photoId":null,"email":"","sessionId":"s1"}}`}
	server := httptest.NewServer(stand)
	t.Cleanup(server.Close)
	return stand, newFormsTestClient(t, server.URL)
}

func (s *presenceStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/ServiceModel/AuthService.svc/Login":
		http.SetCookie(w, &http.Cookie{Name: "BPMCSRF", Value: "csrf-token", Path: "/"})
		_, _ = w.Write([]byte(`{"Code":0}`))
	case "/0/ServiceModel/ApplicationInfoService.svc/GetApplicationInfo":
		_, _ = w.Write([]byte(s.info))
	case "/0/ServiceModel/UserInfoService.svc/GetCurrentUserInfo":
		_, _ = w.Write([]byte(s.user))
	case "/hub/negotiate":
		_, _ = w.Write([]byte(`{"negotiateVersion":1,"connectionId":"id","connectionToken":"tok","availableTransports":[{"transport":"WebSockets"}]}`))
	case "/channel", "/hub":
		s.serveSocket(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *presenceStand) serveSocket(w http.ResponseWriter, r *http.Request) {
	accept := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	w.Header().Set("Upgrade", "websocket")
	w.Header().Set("Connection", "Upgrade")
	w.Header().Set("Sec-WebSocket-Accept", base64.StdEncoding.EncodeToString(accept[:]))
	w.WriteHeader(http.StatusSwitchingProtocols)
	conn, buffered, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	s.cookies <- r.Header.Get("Cookie") + "|" + r.URL.RawQuery
	for {
		opcode, payload, err := presenceReadMasked(buffered.Reader)
		if err != nil {
			return
		}
		if opcode == pageSocketCloseFrame {
			_, _ = conn.Write(append([]byte{0x80 | pageSocketCloseFrame, byte(len(payload))}, payload...))
			return
		}
		text := string(payload)
		if strings.HasPrefix(text, `{"protocol"`) {
			_, _ = conn.Write([]byte{0x80 | pageSocketPing, 0, 0x80 | pageSocketText, 3, '{', '}', 0x1e})
			continue
		}
		if opcode == pageSocketText {
			s.received <- text
		}
	}
}

func presenceReadMasked(reader *bufio.Reader) (byte, []byte, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(reader, head); err != nil {
		return 0, nil, err
	}
	length := int(head[1] & 0x7f)
	if length == 126 {
		extended := make([]byte, 2)
		if _, err := io.ReadFull(reader, extended); err != nil {
			return 0, nil, err
		}
		length = int(extended[0])<<8 | int(extended[1])
	}
	mask, payload := make([]byte, 4), make([]byte, length)
	if _, err := io.ReadFull(reader, mask); err != nil {
		return 0, nil, err
	}
	_, err := io.ReadFull(reader, payload)
	for index := range payload {
		payload[index] ^= mask[index%4]
	}
	return head[0] & 0x0f, payload, err
}

func presenceInfo(serviceURL, transport string) string {
	return `{"applicationInfo":{"serviceUrl":"` + serviceURL + `","clientConnectionClassName":"` + transport + `"}}`
}

func TestNotifyPageSavedBroadcastsTheSaveEvent(t *testing.T) {
	for _, tc := range []struct{ name, info, query string }{
		{"web socket", presenceInfo("/channel", pagePresenceWebSocket), ""},
		{"SignalR", presenceInfo("/hub", pagePresenceSignalR), "id=tok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stand, client := newPresenceStand(t, tc.info)
			if warning := client.notifyPageSaved(context.Background(), "UsrPage_FormPage"); warning != "" {
				t.Fatal(warning)
			}
			if got := <-stand.cookies; got != "BPMCSRF=csrf-token|"+tc.query {
				t.Fatalf("connection carried %q", got)
			}
			text := <-stand.received
			if tc.query != "" {
				var invocation struct {
					Type      int               `json:"type"`
					Target    string            `json:"target"`
					Arguments []json.RawMessage `json:"arguments"`
				}
				if err := json.Unmarshal([]byte(strings.TrimSuffix(text, "\x1e")), &invocation); err != nil || invocation.Type != 1 ||
					invocation.Target != "SendMessage" || len(invocation.Arguments) != 1 {
					t.Fatalf("invocation %q: %v", text, err)
				}
				text = string(invocation.Arguments[0])
			}
			var envelope pagePresenceEnvelope
			if err := json.Unmarshal([]byte(text), &envelope); err != nil {
				t.Fatal(err)
			}
			if len(envelope.ID) != 36 || envelope.Header.Sender != "DesignerPresence_page_usrpage_formpage" ||
				envelope.Header.ChannelType != "BroadcastMsg" || envelope.Header.BodyTypeName != "System.String" {
				t.Fatalf("envelope %#v", envelope)
			}
			want := `{"schemaName":"UsrPage_FormPage","schemaType":"page","schemaCaption":"UsrPage_FormPage","users":[{"sessionId":"s1","id":"u1",` +
				`"name":"Example User","contactId":"c1","contactName":"Example User","photoId":null,"email":"","mode":"save"}]}`
			if envelope.Body != want {
				t.Fatalf("body %s", envelope.Body)
			}
		})
	}
}

func TestNotifyPageSavedExplainsWhyItWasSkipped(t *testing.T) {
	skipped := func(reason string) string {
		return "Designer presence notification skipped: " + reason + " The page save already succeeded."
	}
	for _, tc := range []struct{ name, info, user, want string }{
		{"no application info", `{}`, "", skipped("message-channel application info is unavailable.")},
		{"unreadable application info", `<html>`, "", skipped("message-channel application info is unavailable.")},
		{"unknown transport", presenceInfo("/channel", "Other"), "", skipped("unsupported message-channel transport 'Other'.")},
		{"no session", presenceInfo("/channel", pagePresenceWebSocket), `{"userInfo":{"id":"u1"}}`, skipped("current user info is unavailable or missing sessionId.")},
		{"empty address", presenceInfo("", pagePresenceWebSocket), "", skipped("message-channel serviceUrl is invalid: serviceUrl is empty.")},
		{"foreign host", presenceInfo("ws://example.com/channel", pagePresenceWebSocket), "",
			skipped("message-channel serviceUrl is invalid: serviceUrl host does not match the environment host.")},
		{"refused connection", presenceInfo("/missing", pagePresenceWebSocket), "",
			"Designer presence notification failed: live notification publish failed (WebSocketException). The page save already succeeded."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stand, client := newPresenceStand(t, tc.info)
			if tc.user != "" {
				stand.user = tc.user
			}
			if got := client.notifyPageSaved(context.Background(), "UsrP"); got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
	oauth, err := NewClient(Config{BaseURL: "https://example.com", ClientID: "id", Secret: "replace-me"})
	if err != nil {
		t.Fatal(err)
	}
	if got := oauth.notifyPageSaved(context.Background(), "UsrP"); !strings.Contains(got, "forms-auth cookies require login/password") {
		t.Fatal(got)
	}
}

func TestPagePresenceTargetKeepsTheCookiesOnTheSecureHost(t *testing.T) {
	for _, tc := range []struct{ base, raw, want, problem string }{
		{"https://example.com/app", "channel.ashx", "https://example.com/app/channel.ashx", ""},
		{"https://example.com", "wss://EXAMPLE.com/x?a=1", "https://EXAMPLE.com/x?a=1", ""},
		{"https://example.com", "ws://example.com/x", "", "downgrade"},
		{"https://example.com", "http://example.com/x", "", "downgrade"},
		{"http://example.com", "ftp://example.com/x", "", "scheme 'ftp'"},
	} {
		got, err := pagePresenceTarget(tc.base, tc.raw)
		if tc.problem != "" {
			if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Errorf("%s: %v", tc.raw, err)
			}
			continue
		}
		if err != nil || got.String() != tc.want {
			t.Errorf("%s: %v %v", tc.raw, got, err)
		}
	}
}
