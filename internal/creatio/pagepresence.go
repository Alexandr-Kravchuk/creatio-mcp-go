package creatio

// The Designer Presence event clio's update-page sends after a save (PageDesignerPresenceNotifier): a designer
// that has the page open is told that somebody just updated it. It is best effort: whatever goes wrong becomes
// a warning of a save that already succeeded.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	pagePresenceTimeout   = 5 * time.Second
	pagePresenceWebSocket = "Terrasoft.WebSocketChannel"
	pagePresenceSignalR   = "Terrasoft.SignalRChannel"
	pagePresenceInfoRoute = "ServiceModel/ApplicationInfoService.svc/GetApplicationInfo"
	pagePresenceUserRoute = "ServiceModel/UserInfoService.svc/GetCurrentUserInfo"
)

type pagePresenceApplication struct {
	ServiceURL     string `json:"serviceUrl"`
	ConnectionName string `json:"clientConnectionClassName"`
}

type pagePresenceUserInfo struct {
	ID          *string `json:"id"`
	ContactID   *string `json:"contactId"`
	ContactName *string `json:"contactName"`
	PhotoID     *string `json:"photoId"`
	Email       *string `json:"email"`
	SessionID   *string `json:"sessionId"`
}

type pagePresenceUser struct {
	SessionID   *string `json:"sessionId"`
	ID          *string `json:"id"`
	Name        *string `json:"name"`
	ContactID   *string `json:"contactId"`
	ContactName *string `json:"contactName"`
	PhotoID     *string `json:"photoId"`
	Email       *string `json:"email"`
	Mode        string  `json:"mode"`
}

type pagePresenceBody struct {
	SchemaName    string             `json:"schemaName"`
	SchemaType    string             `json:"schemaType"`
	SchemaCaption string             `json:"schemaCaption"`
	Users         []pagePresenceUser `json:"users"`
}

// pagePresenceEnvelope is clio's MessageChannelEnvelope.
type pagePresenceEnvelope struct {
	ID     string `json:"Id"`
	Header struct {
		Sender       string `json:"Sender"`
		BodyTypeName string `json:"BodyTypeName"`
		ChannelType  string `json:"ChannelType"`
	} `json:"Header"`
	Body string `json:"Body"`
}

func pagePresenceSkipped(reason string) string {
	return "Designer presence notification skipped: " + reason + " The page save already succeeded."
}

// pagePresenceFailed names the step and the kind of the failure only: a transport error can carry the address,
// headers or cookies.
func pagePresenceFailed(step string, err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Sprintf("Designer presence notification failed: %s timed out after %ds. The page save already succeeded.",
			step, int(pagePresenceTimeout/time.Second))
	}
	kind := "WebSocketException"
	if isTransportError(err) || isAuthenticationError(err) {
		kind = "HttpRequestException"
	}
	return fmt.Sprintf("Designer presence notification failed: %s (%s). The page save already succeeded.", step, kind)
}

// notifyPageSaved publishes the save event and returns "" or the warning clio adds to the response.
func (c *Client) notifyPageSaved(ctx context.Context, schemaName string) string {
	if strings.TrimSpace(schemaName) == "" {
		return pagePresenceSkipped("schema name is missing.")
	}
	if strings.TrimSpace(c.config.Login) == "" || strings.TrimSpace(c.config.Password) == "" {
		return pagePresenceSkipped("forms-auth cookies require login/password; OAuth-only or credential-less environments cannot publish the live notification.")
	}
	ctx, cancel := context.WithTimeout(ctx, pagePresenceTimeout)
	defer cancel()
	cookies, err := c.pagePresenceCookies(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return pagePresenceFailed("acquiring browser-session cookies", ctx.Err())
		}
		return pagePresenceFailed("could not obtain browser-session cookies", err)
	}
	if len(cookies) == 0 {
		return pagePresenceSkipped("browser-session storageState did not contain usable cookies.")
	}
	var application struct {
		Info *pagePresenceApplication `json:"applicationInfo"`
	}
	if warning := c.pagePresenceRead(ctx, pagePresenceInfoRoute, &application); warning != "" {
		return warning
	}
	if application.Info == nil {
		return pagePresenceSkipped("message-channel application info is unavailable.")
	}
	name := application.Info.ConnectionName
	if name != pagePresenceWebSocket && name != pagePresenceSignalR {
		if name == "" {
			name = "<empty>"
		}
		return pagePresenceSkipped("unsupported message-channel transport '" + name + "'.")
	}
	var current struct {
		Info *pagePresenceUserInfo `json:"userInfo"`
	}
	if warning := c.pagePresenceRead(ctx, pagePresenceUserRoute, &current); warning != "" {
		return warning
	}
	if current.Info == nil || strings.TrimSpace(derefString(current.Info.SessionID)) == "" {
		return pagePresenceSkipped("current user info is unavailable or missing sessionId.")
	}
	target, err := pagePresenceTarget(c.config.BaseURL, application.Info.ServiceURL)
	if err != nil {
		return pagePresenceSkipped("message-channel serviceUrl is invalid: " + err.Error())
	}
	envelope, err := pagePresenceSaveEnvelope(schemaName, current.Info)
	if err == nil {
		err = c.pagePresencePublish(ctx, name, target, cookies, envelope)
	}
	if err != nil {
		if ctx.Err() != nil {
			return pagePresenceFailed("publishing the live notification", ctx.Err())
		}
		return pagePresenceFailed("live notification publish failed", err)
	}
	return ""
}

// pagePresenceCookies are the cookies of a forms login; a client that calls Creatio with a token logs in once more.
func (c *Client) pagePresenceCookies(ctx context.Context) ([]*http.Cookie, error) {
	session, err := func() (*authSession, error) {
		if c.config.AccessToken != "" || c.config.ClientID != "" {
			return c.formsSession(ctx)
		}
		return c.currentSession(ctx)
	}()
	if err != nil {
		return nil, err
	}
	return session.cookies, nil
}

// pagePresenceRead reads one JSON answer; an unreadable one leaves target empty, as clio's JsonException does.
func (c *Client) pagePresenceRead(ctx context.Context, route string, target any) string {
	payload, err := c.postCreatioServiceJSON(ctx, route, []byte("{}"), pagePresenceTimeout, maxResponseBytes)
	if err != nil {
		if ctx.Err() != nil {
			return pagePresenceFailed("publishing the live notification", ctx.Err())
		}
		if isTransportError(err) || isAuthenticationError(err) {
			return pagePresenceFailed("unexpected error while publishing designer presence", err)
		}
		return ""
	}
	_ = json.Unmarshal(payload, target)
	return ""
}

// pagePresenceTarget resolves serviceUrl. The connection carries the session cookies, so only the
// environment's own host may receive them, and never over plain text when the environment uses TLS.
func pagePresenceTarget(baseURL, raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("serviceUrl is empty.")
	}
	environment, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || !environment.IsAbs() {
		return nil, errors.New("environment URI is not an absolute URI.")
	}
	reference, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("serviceUrl is not a valid URI.")
	}
	root := *environment
	root.Path = strings.TrimRight(root.Path, "/") + "/"
	target := root.ResolveReference(reference)
	if !strings.EqualFold(target.Hostname(), environment.Hostname()) {
		return nil, errors.New("serviceUrl host does not match the environment host.")
	}
	secure := false
	switch target.Scheme {
	case "http", "ws":
		target.Scheme = "http"
	case "https", "wss":
		target.Scheme, secure = "https", true
	default:
		return nil, fmt.Errorf("serviceUrl scheme '%s' is not a supported message-channel transport.", target.Scheme)
	}
	if environment.Scheme == "https" && !secure {
		return nil, errors.New("serviceUrl would downgrade a secured environment to a plaintext transport.")
	}
	return target, nil
}

// pagePresenceSaveEnvelope is BuildSaveEnvelope: a broadcast the designer of this page listens for by sender.
func pagePresenceSaveEnvelope(schemaName string, user *pagePresenceUserInfo) ([]byte, error) {
	name := user.ContactName
	if strings.TrimSpace(derefString(name)) == "" {
		name = user.ID
	}
	body, err := json.Marshal(pagePresenceBody{SchemaName: schemaName, SchemaType: "page", SchemaCaption: schemaName,
		Users: []pagePresenceUser{{SessionID: user.SessionID, ID: user.ID, Name: name, ContactID: user.ContactID,
			ContactName: user.ContactName, PhotoID: user.PhotoID, Email: user.Email, Mode: "save"}}})
	if err != nil {
		return nil, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	envelope := pagePresenceEnvelope{Body: string(body), ID: fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])}
	envelope.Header.Sender = "DesignerPresence_page_" + strings.ToLower(schemaName)
	envelope.Header.BodyTypeName = "System.String"
	envelope.Header.ChannelType = "BroadcastMsg"
	return json.Marshal(envelope)
}

func (c *Client) pagePresencePublish(ctx context.Context, transport string, target *url.URL, cookies []*http.Cookie, envelope []byte) error {
	client := &http.Client{Transport: c.http.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	message := envelope
	if transport == pagePresenceSignalR {
		connected, err := pagePresenceNegotiate(ctx, client, target, cookies)
		if err != nil {
			return err
		}
		target = connected
		message = append(append([]byte(`{"type":1,"target":"SendMessage","arguments":[`), envelope...), "]}\x1e"...)
	}
	socket, err := dialPageSocket(ctx, client, target, cookies)
	if err != nil {
		return err
	}
	defer socket.Close()
	if transport == pagePresenceSignalR {
		if err := pagePresenceHandshake(socket); err != nil {
			return err
		}
	}
	if err := socket.writeText(message); err != nil {
		return err
	}
	return socket.closeNormally()
}

// pagePresenceNegotiate is the SignalR negotiation; only the WebSockets transport is offered here.
func pagePresenceNegotiate(ctx context.Context, client *http.Client, target *url.URL, cookies []*http.Cookie) (*url.URL, error) {
	negotiate := target.JoinPath("negotiate")
	query := target.Query()
	query.Set("negotiateVersion", "1")
	negotiate.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, negotiate.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, transportError{err}
	}
	payload, err := readResponse(response)
	if err != nil {
		return nil, transportError{err}
	}
	var answer struct {
		ConnectionID    string `json:"connectionId"`
		ConnectionToken string `json:"connectionToken"`
		URL             string `json:"url"`
		Error           string `json:"error"`
		Transports      []struct {
			Transport string `json:"transport"`
		} `json:"availableTransports"`
	}
	if response.StatusCode != http.StatusOK || json.Unmarshal(payload, &answer) != nil {
		return nil, fmt.Errorf("SignalR negotiation returned HTTP %d", response.StatusCode)
	}
	token := answer.ConnectionToken
	if token == "" {
		token = answer.ConnectionID
	}
	offered := false
	for _, transport := range answer.Transports {
		offered = offered || transport.Transport == "WebSockets"
	}
	if answer.Error != "" || answer.URL != "" || token == "" || !offered {
		return nil, errors.New("SignalR negotiation did not offer a WebSockets connection")
	}
	connected := *target
	query = target.Query()
	query.Set("id", token)
	connected.RawQuery = query.Encode()
	return &connected, nil
}

func pagePresenceHandshake(socket *pageSocket) error {
	if err := socket.writeText([]byte("{\"protocol\":\"json\",\"version\":1}\x1e")); err != nil {
		return err
	}
	answer, err := socket.readMessage()
	if err != nil {
		return err
	}
	first, _, _ := strings.Cut(string(answer), "\x1e")
	var handshake struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(first), &handshake); err != nil || handshake.Error != "" {
		return errors.New("the SignalR handshake was refused")
	}
	return nil
}
