package v2

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/internal/model/response"

	"github.com/gofiber/fiber/v3"
)

func messagePath(id any) string { return fmt.Sprintf("/api/v1/messages/%v", id) }

func listMessages(t *testing.T, app *fiber.App, conv, userID int, query string) response.PaginatedMessageResponse {
	t.Helper()

	path := convMessagesPath(conv)
	if query != "" {
		path += "?" + query
	}
	resp := doRequest(t, app, http.MethodGet, path, nil, authCookie(t, userID))
	return decodeData[response.PaginatedMessageResponse](t, resp, http.StatusOK)
}

func pageIDs(page response.PaginatedMessageResponse) []int {
	ids := make([]int, len(page.Messages))
	for i, m := range page.Messages {
		ids[i] = m.ID
	}
	return ids
}

// ---------------------------------------------------------------------
// POST /conversations/:id/messages
// ---------------------------------------------------------------------

func TestCreateMessage(t *testing.T) {
	t.Run("text message", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, convMessagesPath(conv),
			map[string]any{"body": "hello"}, authCookie(t, alice))

		msg := decodeData[response.MessageResponse](t, resp, http.StatusCreated)
		if msg.ConversationID != conv || msg.SenderID != alice || derefOr(msg.Body, "") != "hello" {
			t.Errorf("response = %+v", msg)
		}
		if msg.Deleted || msg.Reply != nil || len(msg.Attachments) != 0 {
			t.Errorf("response = %+v, want no reply, attachments or deletion", msg)
		}

		row := getMessageRow(t, msg.ID)
		if row.ConversationID != conv || row.SenderID != alice || derefOr(row.Body, "") != "hello" {
			t.Errorf("row = %+v", row)
		}
		expectCountChange(t, before, map[string]int{"messages": 1})
	})

	t.Run("reply to a message in the same conversation", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		original := createMessage(t, conv, bob, "question?")

		resp := doRequest(t, app, http.MethodPost, convMessagesPath(conv),
			map[string]any{"body": "answer", "reply_to_id": original}, authCookie(t, alice))

		msg := decodeData[response.MessageResponse](t, resp, http.StatusCreated)
		if msg.Reply == nil || msg.Reply.ID != original || msg.Reply.SenderID != bob ||
			derefOr(msg.Reply.Body, "") != "question?" || msg.Reply.Deleted {
			t.Errorf("reply = %+v", msg.Reply)
		}
		expectIntPtr(t, "reply_to_id", getMessageRow(t, msg.ID).ReplyToID, &original)
	})

	t.Run("reply to a deleted message shows it as deleted", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		original := createMessage(t, conv, bob, "secret")
		softDeleteMessage(t, original)

		resp := doRequest(t, app, http.MethodPost, convMessagesPath(conv),
			map[string]any{"body": "answer", "reply_to_id": original}, authCookie(t, alice))

		msg := decodeData[response.MessageResponse](t, resp, http.StatusCreated)
		if msg.Reply == nil || !msg.Reply.Deleted || msg.Reply.Body != nil {
			t.Errorf("reply = %+v, want deleted with no body", msg.Reply)
		}
	})

	t.Run("with attachments", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		photo := createObject(t, alice, "attachment", "verified", "image/png")
		doc := createObject(t, alice, "attachment", "verified", "application/pdf")

		resp := doRequest(t, app, http.MethodPost, convMessagesPath(conv),
			map[string]any{"body": "files", "attachments": []int{photo, doc}}, authCookie(t, alice))

		msg := decodeData[response.MessageResponse](t, resp, http.StatusCreated)
		expectAttachments(t, "response attachments", msg.Attachments, []response.Attachment{
			{ObjectID: photo, Type: "image/png", Size: 1024, Filename: "file"},
			{ObjectID: doc, Type: "application/pdf", Size: 1024, Filename: "file"},
		})
		expectInts(t, "stored attachments", attachmentObjectIDs(t, msg.ID), sorted([]int{photo, doc}))
	})

	t.Run("attachments without a body", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		photo := createObject(t, alice, "attachment", "verified", "image/png")

		resp := doRequest(t, app, http.MethodPost, convMessagesPath(conv),
			map[string]any{"attachments": []int{photo}}, authCookie(t, alice))

		msg := decodeData[response.MessageResponse](t, resp, http.StatusCreated)
		if msg.Body != nil {
			t.Errorf("body = %q, want null", *msg.Body)
		}
		expectAttachments(t, "attachments", msg.Attachments, []response.Attachment{{ObjectID: photo, Type: "image/png", Size: 1024, Filename: "file"}})
	})

	t.Run("exactly 10 attachments is allowed", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		var objects []int
		for range 10 {
			objects = append(objects, createObject(t, alice, "attachment", "verified", "image/png"))
		}

		resp := doRequest(t, app, http.MethodPost, convMessagesPath(conv),
			map[string]any{"attachments": objects}, authCookie(t, alice))

		expectStatus(t, resp, http.StatusCreated)
	})

	t.Run("a member who hid the conversation can still send", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		softDeleteMember(t, conv, alice)

		resp := doRequest(t, app, http.MethodPost, convMessagesPath(conv),
			map[string]any{"body": "back again"}, authCookie(t, alice))

		expectStatus(t, resp, http.StatusCreated)
	})

	invalid := []struct {
		name string
		conv func(f msgFixture) any
		body func(t *testing.T, f msgFixture) any
		as   func(f msgFixture) int
		want int
	}{
		{"no body and no attachments", convOf, func(*testing.T, msgFixture) any {
			return map[string]any{}
		}, aliceOf, http.StatusBadRequest},
		{"body of only whitespace", convOf, func(*testing.T, msgFixture) any {
			return map[string]any{"body": "  \n\t "}
		}, aliceOf, http.StatusBadRequest},
		{"non-member", convOf, func(*testing.T, msgFixture) any {
			return map[string]any{"body": "intruder"}
		}, carolOf, http.StatusForbidden},
		{"conversation that doesn't exist", func(msgFixture) any { return 999999 }, func(*testing.T, msgFixture) any {
			return map[string]any{"body": "hello"}
		}, aliceOf, http.StatusForbidden},
		{"non-numeric conversation id", func(msgFixture) any { return "abc" }, func(*testing.T, msgFixture) any {
			return map[string]any{"body": "hello"}
		}, aliceOf, http.StatusBadRequest},
		{"reply to a message in another conversation", convOf, func(_ *testing.T, f msgFixture) any {
			return map[string]any{"body": "answer", "reply_to_id": f.otherConvMessage}
		}, aliceOf, http.StatusBadRequest},
		{"reply to a message that doesn't exist", convOf, func(*testing.T, msgFixture) any {
			return map[string]any{"body": "answer", "reply_to_id": 999999}
		}, aliceOf, http.StatusBadRequest},
		{"more than 10 attachments", convOf, func(t *testing.T, f msgFixture) any {
			var objects []int
			for range 11 {
				objects = append(objects, createObject(t, f.alice, "attachment", "verified", "image/png"))
			}
			return map[string]any{"attachments": objects}
		}, aliceOf, http.StatusBadRequest},
		{"attachment owned by another user", convOf, func(t *testing.T, f msgFixture) any {
			return map[string]any{"attachments": []int{createObject(t, f.bob, "attachment", "verified", "image/png")}}
		}, aliceOf, http.StatusForbidden},
		{"pending attachment", convOf, func(t *testing.T, f msgFixture) any {
			return map[string]any{"attachments": []int{createObject(t, f.alice, "attachment", "pending", "image/png")}}
		}, aliceOf, http.StatusBadRequest},
		{"rejected attachment", convOf, func(t *testing.T, f msgFixture) any {
			return map[string]any{"attachments": []int{createObject(t, f.alice, "attachment", "rejected", "image/png")}}
		}, aliceOf, http.StatusBadRequest},
		{"avatar object used as an attachment", convOf, func(t *testing.T, f msgFixture) any {
			return map[string]any{"attachments": []int{createObject(t, f.alice, "avatar", "verified", "image/png")}}
		}, aliceOf, http.StatusBadRequest},
		{"attachment that doesn't exist", convOf, func(*testing.T, msgFixture) any {
			return map[string]any{"attachments": []int{999999}}
		}, aliceOf, http.StatusBadRequest},
		{"attachment already sent in another message", convOf, func(t *testing.T, f msgFixture) any {
			object := createObject(t, f.alice, "attachment", "verified", "image/png")
			attachObject(t, f.aliceMessage, object)
			return map[string]any{"attachments": []int{object}}
		}, aliceOf, http.StatusBadRequest},
		{"the same attachment twice", convOf, func(t *testing.T, f msgFixture) any {
			object := createObject(t, f.alice, "attachment", "verified", "image/png")
			return map[string]any{"attachments": []int{object, object}}
		}, aliceOf, http.StatusBadRequest},
		{"malformed JSON", convOf, func(*testing.T, msgFixture) any { return `{"body":` }, aliceOf, http.StatusBadRequest},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newMsgFixture(t)
			body := tt.body(t, f)
			before := tableCounts(t)

			resp := doRequest(t, app, http.MethodPost, convMessagesPath(tt.conv(f)), body, authCookie(t, tt.as(f)))

			expectError(t, resp, tt.want)
			expectTableCountsUnchanged(t, before)
		})
	}
}

type msgFixture struct {
	alice, bob, carol int // carol is not in conv
	conv              int // direct conversation between alice and bob
	aliceMessage      int // an existing message from alice in conv
	otherConvMessage  int // a message in a conversation alice and bob aren't both in
}

func newMsgFixture(t *testing.T) msgFixture {
	t.Helper()

	var f msgFixture
	f.alice = createUser(t, "alice")
	f.bob = createUser(t, "bob")
	f.carol = createUser(t, "carol")
	f.conv = createConversation(t, "direct", nil, f.alice, f.bob)
	f.aliceMessage = createMessage(t, f.conv, f.alice, "earlier")
	other := createConversation(t, "direct", nil, f.bob, f.carol)
	f.otherConvMessage = createMessage(t, other, f.bob, "elsewhere")
	return f
}

func convOf(f msgFixture) any  { return f.conv }
func aliceOf(f msgFixture) int { return f.alice }
func carolOf(f msgFixture) int { return f.carol }

// ---------------------------------------------------------------------
// GET /conversations/:id/messages
// ---------------------------------------------------------------------

func TestListMessages(t *testing.T) {
	t.Run("pages backwards from the newest message", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		ids := createMessages(t, conv, bob, 45)

		// newest page: messages 26-45 in ascending order
		page := listMessages(t, app, conv, alice, "")
		expectInts(t, "page 1", pageIDs(page), ids[25:45])
		expectIntPtr(t, "page 1 previous_cursor", page.PreviousCursor, &ids[25])
		expectIntPtr(t, "page 1 next_cursor", page.NextCursor, nil)

		page = listMessages(t, app, conv, alice, fmt.Sprintf("before=%d", *page.PreviousCursor))
		expectInts(t, "page 2", pageIDs(page), ids[5:25])

		page = listMessages(t, app, conv, alice, fmt.Sprintf("before=%d", *page.PreviousCursor))
		expectInts(t, "page 3", pageIDs(page), ids[0:5])

		page = listMessages(t, app, conv, alice, fmt.Sprintf("before=%d", *page.PreviousCursor))
		expectInts(t, "page 4", pageIDs(page), nil)
		expectIntPtr(t, "page 4 previous_cursor", page.PreviousCursor, nil)
	})

	t.Run("limit is respected and capped at 20", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		ids := createMessages(t, conv, bob, 30)

		expectInts(t, "limit=5", pageIDs(listMessages(t, app, conv, alice, "limit=5")), ids[25:30])
		if n := len(listMessages(t, app, conv, alice, "limit=100").Messages); n != 20 {
			t.Errorf("limit=100 returned %d messages, want 20", n)
		}
	})

	t.Run("at returns messages from that id onwards with cursors both ways", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		ids := createMessages(t, conv, bob, 10)

		page := listMessages(t, app, conv, alice, fmt.Sprintf("at=%d&limit=3", ids[4]))

		expectInts(t, "messages", pageIDs(page), ids[4:7])
		expectIntPtr(t, "previous_cursor", page.PreviousCursor, &ids[3])
		expectIntPtr(t, "next_cursor", page.NextCursor, &ids[7])
	})

	t.Run("only messages from this conversation", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		other := createConversation(t, "group", ptr("other"), alice, bob)
		mine := createMessage(t, conv, bob, "here")
		createMessage(t, other, bob, "there")

		expectInts(t, "messages", pageIDs(listMessages(t, app, conv, alice, "")), []int{mine})
	})

	t.Run("messages cleared by the user are hidden from them only", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		old := createMessages(t, conv, bob, 3)
		setAfterCursor(t, conv, alice, old[2])
		fresh := createMessages(t, conv, bob, 2)

		expectInts(t, "alice", pageIDs(listMessages(t, app, conv, alice, "")), fresh)
		expectInts(t, "bob", pageIDs(listMessages(t, app, conv, bob, "")), append(old, fresh...))
	})

	t.Run("at doesn't return cleared messages", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		old := createMessages(t, conv, bob, 3)
		setAfterCursor(t, conv, alice, old[2])
		fresh := createMessages(t, conv, bob, 2)

		page := listMessages(t, app, conv, alice, fmt.Sprintf("at=%d", old[0]))

		expectInts(t, "messages", pageIDs(page), fresh)
		expectIntPtr(t, "previous_cursor", page.PreviousCursor, nil)
	})

	t.Run("deleted messages have no body or attachments", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		msg := createMessage(t, conv, bob, "oops")
		attachObject(t, msg, createObject(t, bob, "attachment", "attached", "image/png"))
		softDeleteMessage(t, msg)

		page := listMessages(t, app, conv, alice, "")

		if len(page.Messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(page.Messages))
		}
		m := page.Messages[0]
		if !m.Deleted || m.Body != nil || len(m.Attachments) != 0 {
			t.Errorf("deleted message = %+v", m)
		}
	})

	t.Run("includes replies and attachments", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		question := createMessage(t, conv, bob, "question?")
		answer := createMessageFull(t, conv, alice, ptr("answer"), &question)
		photo := createObject(t, alice, "attachment", "attached", "image/png")
		attachObject(t, answer, photo)

		page := listMessages(t, app, conv, bob, "")

		if len(page.Messages) != 2 {
			t.Fatalf("messages = %d, want 2", len(page.Messages))
		}
		got := page.Messages[1]
		if got.Reply == nil || got.Reply.ID != question || derefOr(got.Reply.Body, "") != "question?" {
			t.Errorf("reply = %+v", got.Reply)
		}
		expectAttachments(t, "attachments", got.Attachments, []response.Attachment{{ObjectID: photo, Type: "image/png", Size: 1024, Filename: "file"}})
		if page.Messages[0].Attachments == nil {
			t.Error("attachments is null instead of [] for a message without any")
		}
	})

	invalid := []struct {
		name  string
		query string
	}{
		{"non-numeric before", "before=abc"},
		{"non-numeric at", "at=abc"},
		{"before and at together", "before=5&at=1"},
		{"non-numeric limit", "limit=abc"},
		{"negative limit", "limit=-1"},
		{"zero limit", "limit=0"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			bob := createUser(t, "bob")
			conv := createConversation(t, "direct", nil, alice, bob)
			createMessages(t, conv, bob, 3)

			resp := doRequest(t, app, http.MethodGet, convMessagesPath(conv)+"?"+tt.query, nil, authCookie(t, alice))

			expectError(t, resp, http.StatusBadRequest)
		})
	}

	t.Run("non-member", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")
		conv := createConversation(t, "direct", nil, alice, bob)
		createMessage(t, conv, bob, "private")

		resp := doRequest(t, app, http.MethodGet, convMessagesPath(conv), nil, authCookie(t, carol))

		expectError(t, resp, http.StatusForbidden)
	})
}

// ---------------------------------------------------------------------
// PATCH /messages/:id
// ---------------------------------------------------------------------

func TestEditMessage(t *testing.T) {
	t.Run("sender edits within the edit window", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		msg := createMessage(t, conv, alice, "helo")

		resp := doRequest(t, app, http.MethodPatch, messagePath(msg),
			map[string]any{"body": "hello"}, authCookie(t, alice))

		expectNoContent(t, resp)
		row := getMessageRow(t, msg)
		if derefOr(row.Body, "") != "hello" {
			t.Errorf("body = %q, want hello", derefOr(row.Body, "<nil>"))
		}
		if row.EditedAt == nil {
			t.Error("edited_at not set")
		}
	})

	t.Run("just inside the 15 minute window", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		msg := createMessage(t, conv, alice, "helo")
		setMessageCreatedAt(t, msg, time.Now().Add(-14*time.Minute))

		resp := doRequest(t, app, http.MethodPatch, messagePath(msg),
			map[string]any{"body": "hello"}, authCookie(t, alice))

		expectNoContent(t, resp)
	})

	invalid := []struct {
		name  string
		setup func(t *testing.T, f msgFixture) (path string, as int)
		body  any
		want  int
	}{
		{"someone else's message", func(t *testing.T, f msgFixture) (string, int) {
			return messagePath(f.aliceMessage), f.bob
		}, map[string]any{"body": "edited"}, http.StatusForbidden},
		{"after the edit window", func(t *testing.T, f msgFixture) (string, int) {
			setMessageCreatedAt(t, f.aliceMessage, time.Now().Add(-16*time.Minute))
			return messagePath(f.aliceMessage), f.alice
		}, map[string]any{"body": "edited"}, http.StatusForbidden},
		{"deleted message", func(t *testing.T, f msgFixture) (string, int) {
			softDeleteMessage(t, f.aliceMessage)
			return messagePath(f.aliceMessage), f.alice
		}, map[string]any{"body": "edited"}, http.StatusNotFound},
		{"message that doesn't exist", func(*testing.T, msgFixture) (string, int) {
			return messagePath(999999), 1 // alice: ids restart at 1
		}, map[string]any{"body": "edited"}, http.StatusNotFound},
		{"non-numeric id", func(_ *testing.T, f msgFixture) (string, int) {
			return messagePath("abc"), f.alice
		}, map[string]any{"body": "edited"}, http.StatusBadRequest},
		{"empty body", func(_ *testing.T, f msgFixture) (string, int) {
			return messagePath(f.aliceMessage), f.alice
		}, map[string]any{"body": ""}, http.StatusBadRequest},
		{"body of only whitespace", func(_ *testing.T, f msgFixture) (string, int) {
			return messagePath(f.aliceMessage), f.alice
		}, map[string]any{"body": strings.Repeat(" ", 5)}, http.StatusBadRequest},
		{"malformed JSON", func(_ *testing.T, f msgFixture) (string, int) {
			return messagePath(f.aliceMessage), f.alice
		}, `{"body":`, http.StatusBadRequest},
		{"sender has since been removed from the conversation", func(t *testing.T, f msgFixture) (string, int) {
			group := createConversation(t, "group", ptr("group"), f.alice, f.bob)
			msg := createMessage(t, group, f.alice, "before leaving")
			execSQL(t, `DELETE FROM conversation_members WHERE conversation_id = $1 AND user_id = $2`, group, f.alice)
			return messagePath(msg), f.alice
		}, map[string]any{"body": "edited"}, http.StatusForbidden},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newMsgFixture(t)
			path, as := tt.setup(t, f)
			before := snapshotMessages(t)

			resp := doRequest(t, app, http.MethodPatch, path, tt.body, authCookie(t, as))

			expectError(t, resp, tt.want)
			expectMessagesUnchanged(t, before)
		})
	}
}

// ---------------------------------------------------------------------
// DELETE /messages/:id   (deletes for everyone)
// ---------------------------------------------------------------------

func TestDeleteMessage(t *testing.T) {
	t.Run("sender deletes: body and attachments are removed", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		msg := createMessage(t, conv, alice, "oops")
		photo := createObject(t, alice, "attachment", "attached", "image/png")
		attachObject(t, msg, photo)
		other := createMessage(t, conv, alice, "keep me")

		resp := doRequest(t, app, http.MethodDelete, messagePath(msg), nil, authCookie(t, alice))

		expectNoContent(t, resp)
		row := getMessageRow(t, msg)
		if row.DeletedAt == nil || row.Body != nil {
			t.Errorf("row = %+v, want deleted with no body", row)
		}
		expectInts(t, "attachments", attachmentObjectIDs(t, msg), nil)
		if s := objectStatus(t, photo); s != "unattached" {
			t.Errorf("attachment object status = %q, want unattached", s)
		}
		if getMessageRow(t, other).DeletedAt != nil {
			t.Error("another message was deleted")
		}
	})

	invalid := []struct {
		name  string
		setup func(t *testing.T, f msgFixture) (path string, as int)
		want  int
	}{
		{"someone else's message", func(_ *testing.T, f msgFixture) (string, int) {
			return messagePath(f.aliceMessage), f.bob
		}, http.StatusForbidden},
		{"already deleted", func(t *testing.T, f msgFixture) (string, int) {
			softDeleteMessage(t, f.aliceMessage)
			return messagePath(f.aliceMessage), f.alice
		}, http.StatusNotFound},
		{"message that doesn't exist", func(_ *testing.T, f msgFixture) (string, int) {
			return messagePath(999999), f.alice
		}, http.StatusNotFound},
		{"non-numeric id", func(_ *testing.T, f msgFixture) (string, int) {
			return messagePath("abc"), f.alice
		}, http.StatusBadRequest},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newMsgFixture(t)
			path, as := tt.setup(t, f)
			before := snapshotMessages(t)

			resp := doRequest(t, app, http.MethodDelete, path, nil, authCookie(t, as))

			expectError(t, resp, tt.want)
			expectMessagesUnchanged(t, before)
		})
	}
}

// snapshotMessages captures every message row, to check a failed request
// changed none of them.
func snapshotMessages(t *testing.T) map[int]messageRow {
	t.Helper()

	var ids []int
	rows, err := dbPool.Query(t.Context(), `SELECT id FROM messages`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()

	snap := map[int]messageRow{}
	for _, id := range ids {
		snap[id] = getMessageRow(t, id)
	}
	return snap
}

func expectMessagesUnchanged(t *testing.T, before map[int]messageRow) {
	t.Helper()

	after := snapshotMessages(t)
	if len(after) != len(before) {
		t.Errorf("message count changed: %d -> %d", len(before), len(after))
	}
	for id, b := range before {
		a := after[id]
		if derefOr(a.Body, "<nil>") != derefOr(b.Body, "<nil>") ||
			(a.DeletedAt == nil) != (b.DeletedAt == nil) ||
			(a.EditedAt == nil) != (b.EditedAt == nil) {
			t.Errorf("message %d changed:\nbefore %+v\nafter  %+v", id, b, a)
		}
	}
}
