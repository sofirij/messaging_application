package v2

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"app/internal/model/response"
	"app/internal/model/ws"

	"github.com/gofiber/fiber/v3"
	"github.com/gorilla/websocket"
)

const (
	ticketPath = "/api/v1/ws/ticket"
	// how long to wait for an event that should arrive
	eventTimeout = 3 * time.Second
	// how long to watch for an event that should NOT arrive
	quietPeriod = 400 * time.Millisecond
)

// =====================================================================
// WebSocket test client
// =====================================================================

type wsClient struct {
	conn    *websocket.Conn
	events  chan ws.Event
	closed  chan struct{} // closed when the connection drops
	backlog []ws.Event    // events read while waiting for a different type
}

func getTicket(t *testing.T, app *fiber.App, userID int) string {
	t.Helper()

	resp := doRequest(t, app, http.MethodGet, ticketPath, nil, authCookie(t, userID))
	ticket := decodeData[response.TicketResponse](t, resp, http.StatusOK)
	if ticket.Ticket == "" {
		t.Fatal("empty ticket")
	}
	return ticket.Ticket
}

func wsURL(addr, ticket string) string {
	return fmt.Sprintf("ws://%s/api/v1/ws?ticket=%s", addr, ticket)
}

// connectWS opens a WebSocket for userID and waits until the hub has
// registered it, so no event sent afterwards is missed.
func connectWS(t *testing.T, app *fiber.App, addr string, userID int) *wsClient {
	t.Helper()
	return connectWSWithPingHandler(t, app, addr, userID, nil)
}

// connectWSWithPingHandler is connectWS with a custom handler for the
// server's pings. nil keeps gorilla's default, which answers with a pong.
// A custom handler must send the pong itself if it wants to answer.
func connectWSWithPingHandler(t *testing.T, app *fiber.App, addr string, userID int, onPing func(conn *websocket.Conn, data string) error) *wsClient {
	t.Helper()

	conn, _, err := websocket.DefaultDialer.Dial(wsURL(addr, getTicket(t, app, userID)), nil)
	if err != nil {
		t.Fatalf("connect user %d: %v", userID, err)
	}
	// Set before the reader starts: ping handlers run inside ReadMessage.
	if onPing != nil {
		conn.SetPingHandler(func(data string) error { return onPing(conn, data) })
	}

	c := &wsClient{conn: conn, events: make(chan ws.Event, 100), closed: make(chan struct{})}
	go func() {
		defer close(c.closed)
		defer close(c.events)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var e ws.Event
			if json.Unmarshal(data, &e) == nil {
				c.events <- e
			}
		}
	}()
	t.Cleanup(func() { conn.Close() })

	waitUntilOnline(t, app, userID, true)
	return c
}

func (c *wsClient) send(t *testing.T, eventType string, payload any) {
	t.Helper()

	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.conn.WriteJSON(ws.Event{Type: eventType, Payload: raw}); err != nil {
		t.Fatalf("send %s: %v", eventType, err)
	}
}

// next returns the next event of the given type, keeping others for later.
func (c *wsClient) next(eventType string, timeout time.Duration) (ws.Event, bool) {
	for i, e := range c.backlog {
		if e.Type == eventType {
			c.backlog = append(c.backlog[:i], c.backlog[i+1:]...)
			return e, true
		}
	}

	deadline := time.After(timeout)
	for {
		select {
		case e, ok := <-c.events:
			if !ok {
				return ws.Event{}, false
			}
			if e.Type == eventType {
				return e, true
			}
			c.backlog = append(c.backlog, e)
		case <-deadline:
			return ws.Event{}, false
		}
	}
}

func expectEvent[T any](t *testing.T, c *wsClient, eventType string) T {
	t.Helper()

	e, ok := c.next(eventType, eventTimeout)
	if !ok {
		t.Fatalf("no %s event within %v (other events: %v)", eventType, eventTimeout, eventTypes(c.backlog))
	}

	var payload T
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		t.Fatalf("decode %s payload: %v; payload: %s", eventType, err, e.Payload)
	}
	return payload
}

func expectNoEvent(t *testing.T, c *wsClient, eventType string) {
	t.Helper()

	if e, ok := c.next(eventType, quietPeriod); ok {
		t.Errorf("unexpected %s event: %s", eventType, e.Payload)
	}
}

func eventTypes(events []ws.Event) []string {
	types := make([]string, len(events))
	for i, e := range events {
		types[i] = e.Type
	}
	return types
}

func waitUntilOnline(t *testing.T, app *fiber.App, userID int, want bool) {
	t.Helper()

	deadline := time.Now().Add(eventTimeout)
	for time.Now().Before(deadline) {
		resp := doRequest(t, app, http.MethodGet, mePath, nil, authCookie(t, userID))
		if decodeData[response.UserResponse](t, resp, http.StatusOK).IsOnline == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("user %d is_online never became %v", userID, want)
}

// =====================================================================
// Tickets and connecting
// =====================================================================

func TestWSTicket(t *testing.T) {
	app := setupApp(t)
	alice := createUser(t, "alice")

	resp := doRequest(t, app, http.MethodGet, ticketPath, nil, authCookie(t, alice))

	ticket := decodeData[response.TicketResponse](t, resp, http.StatusOK)
	if ticket.Ticket == "" {
		t.Error("empty ticket")
	}
	within(t, "expires_at", ticket.ExpiresAt, time.Now().Add(30*time.Second), 5*time.Second)
}

func TestWSConnect(t *testing.T) {
	t.Run("a valid ticket connects and marks the user online", func(t *testing.T) {
		app := setupApp(t)
		addr := startServer(t, app)
		alice := createUser(t, "alice")

		connectWS(t, app, addr, alice) // waits for is_online
	})

	t.Run("disconnecting marks the user offline", func(t *testing.T) {
		app := setupApp(t)
		addr := startServer(t, app)
		alice := createUser(t, "alice")
		c := connectWS(t, app, addr, alice)

		c.conn.Close()

		waitUntilOnline(t, app, alice, false)
	})

	rejected := []struct {
		name   string
		ticket func(t *testing.T, app *fiber.App, addr string, userID int) string
	}{
		{"no ticket", func(*testing.T, *fiber.App, string, int) string { return "" }},
		{"unknown ticket", func(*testing.T, *fiber.App, string, int) string { return "not-a-ticket" }},
		{"ticket already used", func(t *testing.T, app *fiber.App, addr string, userID int) string {
			ticket := getTicket(t, app, userID)
			conn, _, err := websocket.DefaultDialer.Dial(wsURL(addr, ticket), nil)
			if err != nil {
				t.Fatalf("first use of the ticket failed: %v", err)
			}
			t.Cleanup(func() { conn.Close() })
			return ticket
		}},
	}
	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			addr := startServer(t, app)
			alice := createUser(t, "alice")
			ticket := tt.ticket(t, app, addr, alice)

			conn, resp, err := websocket.DefaultDialer.Dial(wsURL(addr, ticket), nil)
			if err == nil {
				conn.Close()
				t.Fatal("connection succeeded")
			}
			if resp == nil || resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("handshake response = %v, want 401", resp)
			}
		})
	}

	t.Run("plain HTTP request without upgrade headers", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		ticket := getTicket(t, app, alice)

		resp := doRequest(t, app, http.MethodGet, "/api/v1/ws?ticket="+ticket, nil)

		expectStatus(t, resp, http.StatusUpgradeRequired)
	})
}

// =====================================================================
// Events from HTTP actions
// =====================================================================

// wsFixture: alice and bob share a group; carol is connected but not in it.
type wsFixture struct {
	app                     *fiber.App
	addr                    string
	alice, bob, carol       int
	group                   int
	aliceWS, bobWS, carolWS *wsClient
}

func newWSFixture(t *testing.T) wsFixture {
	t.Helper()

	f := wsFixture{app: setupApp(t)}
	addr := startServer(t, f.app)
	f.addr = addr
	f.alice = createUser(t, "alice")
	f.bob = createUser(t, "bob")
	f.carol = createUser(t, "carol")
	f.group = createConversation(t, "group", ptr("friends"), f.alice, f.bob)

	f.aliceWS = connectWS(t, f.app, addr, f.alice)
	f.bobWS = connectWS(t, f.app, addr, f.bob)
	f.carolWS = connectWS(t, f.app, addr, f.carol)
	return f
}

func TestWSMessageEvents(t *testing.T) {
	t.Run("message.new goes to every member, including the sender, and nobody else", func(t *testing.T) {
		f := newWSFixture(t)

		resp := doRequest(t, f.app, http.MethodPost, convMessagesPath(f.group),
			map[string]any{"body": "hello"}, authCookie(t, f.alice))
		sent := decodeData[response.MessageResponse](t, resp, http.StatusCreated)

		for name, c := range map[string]*wsClient{"bob": f.bobWS, "alice": f.aliceWS} {
			got := expectEvent[response.MessageResponse](t, c, ws.EventMessageNew)
			if got.ID != sent.ID || derefOr(got.Body, "") != "hello" || got.SenderID != f.alice {
				t.Errorf("%s got %+v", name, got)
			}
		}
		expectNoEvent(t, f.carolWS, ws.EventMessageNew)
	})

	t.Run("message.edited", func(t *testing.T) {
		f := newWSFixture(t)
		msg := createMessage(t, f.group, f.alice, "helo")

		expectNoContent(t, doRequest(t, f.app, http.MethodPatch, messagePath(msg),
			map[string]any{"body": "hello"}, authCookie(t, f.alice)))

		got := expectEvent[ws.MessageEditedPayload](t, f.bobWS, ws.EventMessageEdited)
		want := ws.MessageEditedPayload{ConversationID: f.group, MessageID: msg, Body: "hello"}
		if got != want {
			t.Errorf("payload = %+v, want %+v", got, want)
		}
		expectNoEvent(t, f.carolWS, ws.EventMessageEdited)
	})

	t.Run("message.deleted", func(t *testing.T) {
		f := newWSFixture(t)
		msg := createMessage(t, f.group, f.alice, "oops")

		expectNoContent(t, doRequest(t, f.app, http.MethodDelete, messagePath(msg), nil, authCookie(t, f.alice)))

		got := expectEvent[ws.MessageDeletedPayload](t, f.bobWS, ws.EventMessageDeleted)
		want := ws.MessageDeletedPayload{ConversationID: f.group, MessageID: msg}
		if got != want {
			t.Errorf("payload = %+v, want %+v", got, want)
		}
		expectNoEvent(t, f.carolWS, ws.EventMessageDeleted)
	})

	t.Run("failed requests send no events", func(t *testing.T) {
		f := newWSFixture(t)
		msg := createMessage(t, f.group, f.alice, "mine")

		// carol isn't a member; bob doesn't own the message
		doRequest(t, f.app, http.MethodPost, convMessagesPath(f.group), map[string]any{"body": "x"}, authCookie(t, f.carol))
		doRequest(t, f.app, http.MethodPatch, messagePath(msg), map[string]any{"body": "x"}, authCookie(t, f.bob))
		doRequest(t, f.app, http.MethodDelete, messagePath(msg), nil, authCookie(t, f.bob))

		for _, eventType := range []string{ws.EventMessageNew, ws.EventMessageEdited, ws.EventMessageDeleted} {
			expectNoEvent(t, f.aliceWS, eventType)
		}
	})

	t.Run("every open connection of a user gets the event", func(t *testing.T) {
		f := newWSFixture(t)
		bobSecondDevice := connectWS(t, f.app, f.addr, f.bob)
		// wait until the hub has registered the second connection: alice
		// gets a user.online for each of bob's connections
		expectEvent[ws.UserOnlinePayload](t, f.aliceWS, ws.EventUserOnline)
		expectEvent[ws.UserOnlinePayload](t, f.aliceWS, ws.EventUserOnline)

		expectStatus(t, doRequest(t, f.app, http.MethodPost, convMessagesPath(f.group),
			map[string]any{"body": "hello"}, authCookie(t, f.alice)), http.StatusCreated)

		expectEvent[response.MessageResponse](t, f.bobWS, ws.EventMessageNew)
		expectEvent[response.MessageResponse](t, bobSecondDevice, ws.EventMessageNew)
	})
}

func TestWSConversationEvents(t *testing.T) {
	t.Run("conversation.new goes to the new members", func(t *testing.T) {
		f := newWSFixture(t)

		resp := doRequest(t, f.app, http.MethodPost, conversationsPath,
			map[string]any{"type": "group", "name": "new group", "user_ids": []int{f.bob}}, authCookie(t, f.alice))
		created := decodeData[response.ConversationResponse](t, resp, http.StatusCreated)

		got := expectEvent[response.ConversationResponse](t, f.bobWS, ws.EventConversationNew)
		if got.ID != created.ID {
			t.Errorf("conversation id = %d, want %d", got.ID, created.ID)
		}
		expectEvent[response.ConversationResponse](t, f.aliceWS, ws.EventConversationNew)
		expectNoEvent(t, f.carolWS, ws.EventConversationNew)
	})

	t.Run("member.added goes to existing members and the new member", func(t *testing.T) {
		f := newWSFixture(t)

		expectStatus(t, doRequest(t, f.app, http.MethodPost, membersPath(f.group),
			map[string]any{"user_ids": []int{f.carol}}, authCookie(t, f.alice)), http.StatusCreated)

		for name, c := range map[string]*wsClient{"bob": f.bobWS, "carol": f.carolWS} {
			got := expectEvent[ws.MemberAddedPayload](t, c, ws.EventMemberAdded)
			if got.ConversationID != f.group || got.User.ID != f.carol || got.User.Username != "carol" {
				t.Errorf("%s got %+v", name, got)
			}
		}
	})

	t.Run("member.removed goes to remaining members and the removed user", func(t *testing.T) {
		f := newWSFixture(t)

		expectNoContent(t, doRequest(t, f.app, http.MethodDelete, memberPath(f.group, f.bob), nil, authCookie(t, f.alice)))

		want := ws.MemberRemovedPayload{ConversationID: f.group, UserID: f.bob}
		for name, c := range map[string]*wsClient{"alice": f.aliceWS, "bob": f.bobWS} {
			if got := expectEvent[ws.MemberRemovedPayload](t, c, ws.EventMemberRemoved); got != want {
				t.Errorf("%s got %+v, want %+v", name, got, want)
			}
		}
		expectNoEvent(t, f.carolWS, ws.EventMemberRemoved)
	})
}

// =====================================================================
// Events sent by clients
// =====================================================================

func TestWSTyping(t *testing.T) {
	for _, tt := range []struct{ send, receive string }{
		{ws.EventTypingStart, ws.EventUserTypingStart},
		{ws.EventTypingStop, ws.EventUserTypingStop},
	} {
		t.Run(tt.send+" is forwarded to the other members", func(t *testing.T) {
			f := newWSFixture(t)

			f.bobWS.send(t, tt.send, ws.TypingPayloadInbound{ConversationID: f.group})

			got := expectEvent[ws.TypingPayloadOutbound](t, f.aliceWS, tt.receive)
			want := ws.TypingPayloadOutbound{ConversationID: f.group, UserID: f.bob}
			if got != want {
				t.Errorf("payload = %+v, want %+v", got, want)
			}
			expectNoEvent(t, f.carolWS, tt.receive)
		})
	}

	t.Run("a non-member can't send typing events into a conversation", func(t *testing.T) {
		f := newWSFixture(t)

		f.carolWS.send(t, ws.EventTypingStart, ws.TypingPayloadInbound{ConversationID: f.group})

		expectNoEvent(t, f.aliceWS, ws.EventUserTypingStart)
		expectNoEvent(t, f.bobWS, ws.EventUserTypingStart)
	})

	t.Run("malformed messages are ignored and the connection stays open", func(t *testing.T) {
		f := newWSFixture(t)

		if err := f.bobWS.conn.WriteMessage(websocket.TextMessage, []byte("not json")); err != nil {
			t.Fatal(err)
		}
		f.bobWS.send(t, ws.EventTypingStart, "not an object")
		f.bobWS.send(t, "unknown.event", map[string]any{})
		f.bobWS.send(t, ws.EventTypingStart, ws.TypingPayloadInbound{ConversationID: f.group})

		expectEvent[ws.TypingPayloadOutbound](t, f.aliceWS, ws.EventUserTypingStart)
	})
}

func TestWSMessageRead(t *testing.T) {
	t.Run("marks the message read and tells the conversation", func(t *testing.T) {
		f := newWSFixture(t)
		msg := createMessage(t, f.group, f.alice, "read me")

		f.bobWS.send(t, ws.EventMessageRead, ws.MessageReadPayload{ConversationID: f.group, MessageID: msg})

		got := expectEvent[ws.MessageSeenPayload](t, f.aliceWS, ws.EventMessageSeen)
		want := ws.MessageSeenPayload{UserID: f.bob, ConversationID: f.group, MessageID: msg}
		if got != want {
			t.Errorf("payload = %+v, want %+v", got, want)
		}
		expectIntPtr(t, "bob last_message_read", getMemberRow(t, f.group, f.bob).LastMessageRead, &msg)
		expectNoEvent(t, f.carolWS, ws.EventMessageSeen)
	})

	t.Run("reading an older message doesn't move the read position back", func(t *testing.T) {
		f := newWSFixture(t)
		older := createMessage(t, f.group, f.alice, "older")
		newer := createMessage(t, f.group, f.alice, "newer")
		setLastMessageRead(t, f.group, f.bob, newer)

		f.bobWS.send(t, ws.EventMessageRead, ws.MessageReadPayload{ConversationID: f.group, MessageID: older})

		// give the server time to process it
		f.aliceWS.next(ws.EventMessageSeen, quietPeriod)
		expectIntPtr(t, "bob last_message_read", getMemberRow(t, f.group, f.bob).LastMessageRead, &newer)
	})

	rejected := []struct {
		name    string
		payload func(t *testing.T, f wsFixture) (sender *wsClient, p ws.MessageReadPayload)
		reader  func(f wsFixture) int
	}{
		{"own message", func(t *testing.T, f wsFixture) (*wsClient, ws.MessageReadPayload) {
			msg := createMessage(t, f.group, f.bob, "mine")
			return f.bobWS, ws.MessageReadPayload{ConversationID: f.group, MessageID: msg}
		}, func(f wsFixture) int { return f.bob }},
		{"conversation the reader isn't in", func(t *testing.T, f wsFixture) (*wsClient, ws.MessageReadPayload) {
			msg := createMessage(t, f.group, f.alice, "private")
			return f.carolWS, ws.MessageReadPayload{ConversationID: f.group, MessageID: msg}
		}, func(f wsFixture) int { return f.carol }},
		{"message from another conversation", func(t *testing.T, f wsFixture) (*wsClient, ws.MessageReadPayload) {
			other := createConversation(t, "group", ptr("other"), f.alice, f.carol)
			msg := createMessage(t, other, f.alice, "elsewhere")
			return f.bobWS, ws.MessageReadPayload{ConversationID: f.group, MessageID: msg}
		}, func(f wsFixture) int { return f.bob }},
		{"message that doesn't exist", func(t *testing.T, f wsFixture) (*wsClient, ws.MessageReadPayload) {
			return f.bobWS, ws.MessageReadPayload{ConversationID: f.group, MessageID: 999999}
		}, func(f wsFixture) int { return f.bob }},
	}
	for _, tt := range rejected {
		t.Run(tt.name+" sends an error event back and changes nothing", func(t *testing.T) {
			f := newWSFixture(t)
			sender, payload := tt.payload(t, f)

			sender.send(t, ws.EventMessageRead, payload)

			got := expectEvent[ws.ErrorPayload](t, sender, ws.EventError)
			if got.Ref != ws.EventMessageRead || got.Message == "" {
				t.Errorf("error payload = %+v", got)
			}
			expectNoEvent(t, f.aliceWS, ws.EventMessageSeen)
			if row := getMemberRow(t, f.group, tt.reader(f)); row != nil {
				expectIntPtr(t, "last_message_read", row.LastMessageRead, nil)
			}
		})
	}
}

// =====================================================================
// Online status
// =====================================================================

func TestWSOnlineStatus(t *testing.T) {
	t.Run("people who share a conversation see each other come online and go offline", func(t *testing.T) {
		app := setupApp(t)
		addr := startServer(t, app)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol") // shares nothing with bob
		createConversation(t, "direct", nil, alice, bob)

		aliceWS := connectWS(t, app, addr, alice)
		carolWS := connectWS(t, app, addr, carol)
		bobWS := connectWS(t, app, addr, bob)

		if got := expectEvent[ws.UserOnlinePayload](t, aliceWS, ws.EventUserOnline); got.UserID != bob {
			t.Errorf("user.online for %d, want %d", got.UserID, bob)
		}
		expectNoEvent(t, carolWS, ws.EventUserOnline)

		bobWS.conn.Close()

		got := expectEvent[ws.UserOfflinePayload](t, aliceWS, ws.EventUserOffline)
		if got.UserID != bob {
			t.Errorf("user.offline for %d, want %d", got.UserID, bob)
		}
		within(t, "last_seen_at", got.LastSeenAt, time.Now(), 5*time.Second)
		if row := getUserRow(t, bob); row.LastSeenAt == nil {
			t.Error("last_seen_at not stored")
		}
		expectNoEvent(t, carolWS, ws.EventUserOffline)
	})

	t.Run("closing one of two connections doesn't mark the user offline", func(t *testing.T) {
		app := setupApp(t)
		addr := startServer(t, app)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		createConversation(t, "direct", nil, alice, bob)

		aliceWS := connectWS(t, app, addr, alice)
		bobPhone := connectWS(t, app, addr, bob)
		connectWS(t, app, addr, bob) // bob's laptop

		// connectWS can't tell when the hub registers a second connection
		// (bob is already online), but each registration sends alice a
		// user.online, so wait for both.
		expectEvent[ws.UserOnlinePayload](t, aliceWS, ws.EventUserOnline)
		expectEvent[ws.UserOnlinePayload](t, aliceWS, ws.EventUserOnline)

		bobPhone.conn.Close()

		expectNoEvent(t, aliceWS, ws.EventUserOffline)
		waitUntilOnline(t, app, bob, true)
	})
}

// =====================================================================
// Heartbeat (ping/pong)
// =====================================================================

// withHeartbeat shortens the ping interval and pong timeout for one test.
// Call it before setupApp, which reads them from cfg.
func withHeartbeat(t *testing.T, pingInterval, pongDelay time.Duration) {
	t.Helper()

	oldPing, oldPong := cfg.PingInterval, cfg.PongDelay
	cfg.PingInterval, cfg.PongDelay = pingInterval, pongDelay
	t.Cleanup(func() { cfg.PingInterval, cfg.PongDelay = oldPing, oldPong })
}

func TestWSHeartbeat(t *testing.T) {
	const (
		pingInterval = 100 * time.Millisecond
		pongDelay    = 300 * time.Millisecond
	)

	answerPing := func(conn *websocket.Conn, data string) error {
		return conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(time.Second))
	}

	t.Run("the server pings at the configured interval", func(t *testing.T) {
		withHeartbeat(t, pingInterval, pongDelay)
		app := setupApp(t)
		addr := startServer(t, app)
		alice := createUser(t, "alice")

		pings := make(chan time.Time, 100)
		connectWSWithPingHandler(t, app, addr, alice, func(conn *websocket.Conn, data string) error {
			pings <- time.Now()
			return answerPing(conn, data)
		})

		time.Sleep(5*pingInterval + pingInterval/2)

		// about 5 pings; allow for scheduling jitter either way
		if n := len(pings); n < 3 || n > 7 {
			t.Errorf("got %d pings in %v, want about 5 at a %v interval", n, 5*pingInterval+pingInterval/2, pingInterval)
		}
	})

	t.Run("a client that answers pings stays connected past the pong timeout", func(t *testing.T) {
		withHeartbeat(t, pingInterval, pongDelay)
		app := setupApp(t)
		addr := startServer(t, app)
		alice := createUser(t, "alice")

		c := connectWS(t, app, addr, alice) // gorilla answers pings by default

		select {
		case <-c.closed:
			t.Fatal("connection dropped although the client answered every ping")
		case <-time.After(3 * pongDelay):
		}
		waitUntilOnline(t, app, alice, true)
	})

	t.Run("a client that stops answering is disconnected after the pong timeout", func(t *testing.T) {
		withHeartbeat(t, pingInterval, pongDelay)
		app := setupApp(t)
		addr := startServer(t, app)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		createConversation(t, "direct", nil, alice, bob)

		aliceWS := connectWS(t, app, addr, alice)
		bobWS := connectWSWithPingHandler(t, app, addr, bob, func(*websocket.Conn, string) error {
			return nil // ignore the ping: never send a pong
		})
		connected := time.Now()

		// not dropped early
		select {
		case <-bobWS.closed:
			t.Fatalf("dropped after %v, before the %v pong timeout", time.Since(connected), pongDelay)
		case <-time.After(pongDelay / 2):
		}

		// dropped once the timeout passes
		select {
		case <-bobWS.closed:
		case <-time.After(pongDelay + time.Second):
			t.Fatalf("still connected %v after the %v pong timeout", time.Since(connected), pongDelay)
		}

		if got := expectEvent[ws.UserOfflinePayload](t, aliceWS, ws.EventUserOffline); got.UserID != bob {
			t.Errorf("user.offline for %d, want %d", got.UserID, bob)
		}
		waitUntilOnline(t, app, bob, false)
	})
}
