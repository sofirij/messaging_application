package v2

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"app/internal/model/response"
)

const conversationsPath = "/api/v1/conversations"

func conversationPath(id any) string { return fmt.Sprintf("%s/%v", conversationsPath, id) }
func membersPath(id any) string      { return conversationPath(id) + "/members" }
func memberPath(id, uid any) string  { return fmt.Sprintf("%s/%v", membersPath(id), uid) }
func convAvatarPath(id any) string   { return conversationPath(id) + "/avatar" }
func convMessagesPath(id any) string { return conversationPath(id) + "/messages" }

func userIDs(users []response.UserResponse) []int {
	ids := make([]int, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	slices.Sort(ids)
	return ids
}

// ---------------------------------------------------------------------
// GET /conversations
// ---------------------------------------------------------------------

func TestListConversations(t *testing.T) {
	t.Run("returns only the user's conversations, newest activity first", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")

		older := createConversation(t, "group", ptr("older"), alice, bob)
		newer := createConversation(t, "group", ptr("newer"), alice, carol)
		createConversation(t, "group", ptr("not mine"), bob, carol)
		// a message in the older conversation makes it the most recent
		createMessage(t, older, bob, "bump")

		resp := doRequest(t, app, http.MethodGet, conversationsPath, nil, authCookie(t, alice))

		convs := decodeData[[]response.ConversationResponse](t, resp, http.StatusOK)
		var ids []int
		for _, c := range convs {
			ids = append(ids, c.ID)
		}
		expectInts(t, "conversation order", ids, []int{older, newer})
	})

	t.Run("direct conversations show the other user's name and avatar", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		bobsAvatar := createObject(t, bob, "avatar", "attached", "image/png")
		setUserAvatar(t, bob, bobsAvatar)
		createConversation(t, "direct", nil, alice, bob)

		resp := doRequest(t, app, http.MethodGet, conversationsPath, nil, authCookie(t, alice))

		convs := decodeData[[]response.ConversationResponse](t, resp, http.StatusOK)
		if len(convs) != 1 {
			t.Fatalf("conversations = %d, want 1", len(convs))
		}
		if convs[0].Name != "bob" {
			t.Errorf("name = %q, want bob", convs[0].Name)
		}
		expectIntPtr(t, "avatar_id", convs[0].AvatarID, &bobsAvatar)
	})

	t.Run("includes the last message and read positions", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		first := createMessage(t, conv, bob, "first")
		last := createMessage(t, conv, alice, "last")
		setLastMessageRead(t, conv, alice, first)
		setLastMessageRead(t, conv, bob, last)

		resp := doRequest(t, app, http.MethodGet, conversationsPath, nil, authCookie(t, alice))

		convs := decodeData[[]response.ConversationResponse](t, resp, http.StatusOK)
		if len(convs) != 1 {
			t.Fatalf("conversations = %d, want 1", len(convs))
		}
		c := convs[0]
		if c.LastMessageSentInConversation == nil || c.LastMessageSentInConversation.ID != last {
			t.Errorf("last message = %+v, want id %d", c.LastMessageSentInConversation, last)
		}
		expectIntPtr(t, "last_message_read_by_user", c.LastMessageReadByUser, &first)
		expectIntPtr(t, "last_message_read_in_conversation", c.LastMessageReadInConversation, &last)
	})

	t.Run("a conversation the user deleted is hidden until a new message arrives", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		createMessage(t, conv, bob, "old")

		// delete it the way the frontend does: this route only
		expectNoContent(t, doRequest(t, app, http.MethodDelete, conversationPath(conv), nil, authCookie(t, alice)))

		resp := doRequest(t, app, http.MethodGet, conversationsPath, nil, authCookie(t, alice))
		if raw := rawData(t, resp); raw != "[]" {
			t.Errorf("deleted conversation still listed: %s", raw)
		}

		// bob still sees it
		resp = doRequest(t, app, http.MethodGet, conversationsPath, nil, authCookie(t, bob))
		if convs := decodeData[[]response.ConversationResponse](t, resp, http.StatusOK); len(convs) != 1 {
			t.Errorf("bob's conversations = %d, want 1", len(convs))
		}

		createMessage(t, conv, bob, "new")

		resp = doRequest(t, app, http.MethodGet, conversationsPath, nil, authCookie(t, alice))
		if convs := decodeData[[]response.ConversationResponse](t, resp, http.StatusOK); len(convs) != 1 {
			t.Errorf("conversation didn't come back after a new message")
		}
	})

	t.Run("no conversations returns an empty list, not null", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodGet, conversationsPath, nil, authCookie(t, alice))

		expectStatus(t, resp, http.StatusOK)
		if raw := rawData(t, resp); raw != "[]" {
			t.Errorf("data = %s, want []", raw)
		}
	})
}

// ---------------------------------------------------------------------
// POST /conversations
// ---------------------------------------------------------------------

func TestCreateConversation(t *testing.T) {
	t.Run("group", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, conversationsPath,
			map[string]any{"type": "group", "name": "friends", "user_ids": []int{bob, carol}},
			authCookie(t, alice))

		conv := decodeData[response.ConversationResponse](t, resp, http.StatusCreated)
		if conv.Type != "group" || conv.Name != "friends" || conv.CreatedBy != alice {
			t.Errorf("response = %+v", conv)
		}
		if conv.LastMessageSentInConversation != nil {
			t.Error("new conversation has a last message")
		}

		row := getConversationRow(t, conv.ID)
		if row.Type != "group" || derefOr(row.Name, "") != "friends" || row.CreatedBy != alice {
			t.Errorf("row = %+v", row)
		}
		expectInts(t, "members", memberIDs(t, conv.ID), sorted([]int{alice, bob, carol}))
		expectCountChange(t, before, map[string]int{"conversations": 1, "conversation_members": 3})
	})

	t.Run("direct conversation is named after the other user", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")

		resp := doRequest(t, app, http.MethodPost, conversationsPath,
			map[string]any{"type": "direct", "user_ids": []int{bob}}, authCookie(t, alice))

		conv := decodeData[response.ConversationResponse](t, resp, http.StatusCreated)
		if conv.Type != "direct" || conv.Name != "bob" {
			t.Errorf("response = %+v, want direct named bob", conv)
		}
		expectInts(t, "members", memberIDs(t, conv.ID), sorted([]int{alice, bob}))
	})

	t.Run("the creator's own id in user_ids is ignored", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")

		resp := doRequest(t, app, http.MethodPost, conversationsPath,
			map[string]any{"type": "group", "name": "friends", "user_ids": []int{alice, bob}},
			authCookie(t, alice))

		conv := decodeData[response.ConversationResponse](t, resp, http.StatusCreated)
		expectInts(t, "members", memberIDs(t, conv.ID), sorted([]int{alice, bob}))
	})

	t.Run("duplicate user ids add the member once", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")

		resp := doRequest(t, app, http.MethodPost, conversationsPath,
			map[string]any{"type": "group", "name": "friends", "user_ids": []int{bob, bob}},
			authCookie(t, alice))

		conv := decodeData[response.ConversationResponse](t, resp, http.StatusCreated)
		expectInts(t, "members", memberIDs(t, conv.ID), sorted([]int{alice, bob}))
	})

	t.Run("a second direct conversation with the same user is a conflict", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		createConversation(t, "direct", nil, alice, bob)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, conversationsPath,
			map[string]any{"type": "direct", "user_ids": []int{bob}}, authCookie(t, alice))

		expectError(t, resp, http.StatusConflict)
		expectTableCountsUnchanged(t, before)
	})

	t.Run("recreating a direct conversation you deleted brings back the old one", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		existing := createConversation(t, "direct", nil, alice, bob)
		old := createMessage(t, existing, bob, "old message")
		softDeleteMember(t, existing, alice)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, conversationsPath,
			map[string]any{"type": "direct", "user_ids": []int{bob}}, authCookie(t, alice))

		conv := decodeData[response.ConversationResponse](t, resp, http.StatusCreated)
		if conv.ID != existing {
			t.Errorf("id = %d, want the existing conversation %d", conv.ID, existing)
		}
		member := getMemberRow(t, existing, alice)
		if member == nil || member.DeletedAt != nil {
			t.Errorf("alice's membership not restored: %+v", member)
		}
		// the old history stays hidden from alice
		expectIntPtr(t, "after_cursor", member.AfterCursor, &old)
		expectTableCountsUnchanged(t, before)
	})

	invalid := []struct {
		name string
		body func(alice, bob, carol, deleted int) any
	}{
		{"invalid type", func(_, bob, _, _ int) any {
			return map[string]any{"type": "channel", "name": "x", "user_ids": []int{bob}}
		}},
		{"no user ids", func(_, _, _, _ int) any {
			return map[string]any{"type": "group", "name": "friends", "user_ids": []int{}}
		}},
		{"only yourself", func(alice, _, _, _ int) any {
			return map[string]any{"type": "direct", "user_ids": []int{alice}}
		}},
		{"group without a name", func(_, bob, _, _ int) any {
			return map[string]any{"type": "group", "user_ids": []int{bob}}
		}},
		{"group name shorter than 3 characters", func(_, bob, _, _ int) any {
			return map[string]any{"type": "group", "name": "ab", "user_ids": []int{bob}}
		}},
		{"group name of only spaces", func(_, bob, _, _ int) any {
			return map[string]any{"type": "group", "name": "     ", "user_ids": []int{bob}}
		}},
		{"direct conversation with two other users", func(_, bob, carol, _ int) any {
			return map[string]any{"type": "direct", "user_ids": []int{bob, carol}}
		}},
		{"user that doesn't exist", func(_, _, _, _ int) any {
			return map[string]any{"type": "group", "name": "friends", "user_ids": []int{999999}}
		}},
		{"direct with a user that doesn't exist", func(_, _, _, _ int) any {
			return map[string]any{"type": "direct", "user_ids": []int{999999}}
		}},
		{"deleted user", func(_, _, _, deleted int) any {
			return map[string]any{"type": "group", "name": "friends", "user_ids": []int{deleted}}
		}},
		{"malformed JSON", func(_, _, _, _ int) any { return `{"type": "group",` }},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			bob := createUser(t, "bob")
			carol := createUser(t, "carol")
			deleted := createUser(t, "deleted")
			softDeleteUser(t, deleted)
			before := tableCounts(t)

			resp := doRequest(t, app, http.MethodPost, conversationsPath,
				tt.body(alice, bob, carol, deleted), authCookie(t, alice))

			expectError(t, resp, http.StatusBadRequest)
			expectTableCountsUnchanged(t, before)
		})
	}
}

// ---------------------------------------------------------------------
// GET /conversations/:id
// ---------------------------------------------------------------------

func TestGetConversation(t *testing.T) {
	t.Run("member gets the conversation", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)
		avatar := createObject(t, alice, "avatar", "attached", "image/png")
		setConversationAvatar(t, conv, avatar)
		msg := createMessage(t, conv, alice, "hello")

		resp := doRequest(t, app, http.MethodGet, conversationPath(conv), nil, authCookie(t, bob))

		got := decodeData[response.ConversationResponse](t, resp, http.StatusOK)
		if got.ID != conv || got.Name != "friends" || got.Type != "group" || got.CreatedBy != alice {
			t.Errorf("response = %+v", got)
		}
		expectIntPtr(t, "avatar_id", got.AvatarID, &avatar)
		if got.LastMessageSentInConversation == nil || got.LastMessageSentInConversation.ID != msg {
			t.Errorf("last message = %+v, want %d", got.LastMessageSentInConversation, msg)
		}
	})

	t.Run("direct conversation is named after the other user", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)

		resp := doRequest(t, app, http.MethodGet, conversationPath(conv), nil, authCookie(t, alice))

		if got := decodeData[response.ConversationResponse](t, resp, http.StatusOK); got.Name != "bob" {
			t.Errorf("name = %q, want bob", got.Name)
		}
	})

	errors := []struct {
		name string
		path func(conv int) string
		want int
	}{
		{"non-member", func(conv int) string { return conversationPath(conv) }, http.StatusForbidden},
		{"conversation that doesn't exist", func(int) string { return conversationPath(999999) }, http.StatusForbidden},
		{"non-numeric id", func(int) string { return conversationPath("abc") }, http.StatusBadRequest},
	}
	for _, tt := range errors {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			bob := createUser(t, "bob")
			carol := createUser(t, "carol")
			conv := createConversation(t, "group", ptr("friends"), alice, bob)

			resp := doRequest(t, app, http.MethodGet, tt.path(conv), nil, authCookie(t, carol))

			expectError(t, resp, tt.want)
		})
	}
}

// ---------------------------------------------------------------------
// DELETE /conversations/:id   (hides it for the requesting user only)
// ---------------------------------------------------------------------

func TestDeleteConversation(t *testing.T) {
	t.Run("hides it for the user only", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		msg := createMessage(t, conv, bob, "hi")
		setLastMessageRead(t, conv, alice, msg)
		setLastMessageRead(t, conv, bob, msg)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodDelete, conversationPath(conv), nil, authCookie(t, alice))

		expectNoContent(t, resp)
		aliceRow := getMemberRow(t, conv, alice)
		if aliceRow == nil || aliceRow.DeletedAt == nil {
			t.Fatalf("alice's membership not marked deleted: %+v", aliceRow)
		}
		expectIntPtr(t, "alice last_message_read", aliceRow.LastMessageRead, nil)

		bobRow := getMemberRow(t, conv, bob)
		if bobRow.DeletedAt != nil {
			t.Error("bob's membership was deleted too")
		}
		expectIntPtr(t, "bob last_message_read", bobRow.LastMessageRead, &msg)
		expectTableCountsUnchanged(t, before)
	})

	errors := []struct {
		name string
		path func(conv int) string
		want int
	}{
		{"non-member", func(conv int) string { return conversationPath(conv) }, http.StatusForbidden},
		{"non-numeric id", func(int) string { return conversationPath("abc") }, http.StatusBadRequest},
	}
	for _, tt := range errors {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			bob := createUser(t, "bob")
			carol := createUser(t, "carol")
			conv := createConversation(t, "direct", nil, alice, bob)

			resp := doRequest(t, app, http.MethodDelete, tt.path(conv), nil, authCookie(t, carol))

			expectError(t, resp, tt.want)
			for _, u := range []int{alice, bob} {
				if row := getMemberRow(t, conv, u); row.DeletedAt != nil {
					t.Errorf("member %d was deleted", u)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------
// GET /conversations/:id/members
// ---------------------------------------------------------------------

func TestGetMembers(t *testing.T) {
	t.Run("returns every member", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")
		createUser(t, "dave")
		conv := createConversation(t, "group", ptr("friends"), alice, bob, carol)

		resp := doRequest(t, app, http.MethodGet, membersPath(conv), nil, authCookie(t, alice))

		members := decodeData[[]response.UserResponse](t, resp, http.StatusOK)
		expectInts(t, "members", userIDs(members), sorted([]int{alice, bob, carol}))
		for _, m := range members {
			if m.Username == "" {
				t.Errorf("member %d has no username", m.ID)
			}
		}
	})

	t.Run("non-member", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)

		resp := doRequest(t, app, http.MethodGet, membersPath(conv), nil, authCookie(t, carol))

		expectError(t, resp, http.StatusForbidden)
	})

	t.Run("non-numeric id", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodGet, membersPath("abc"), nil, authCookie(t, alice))

		expectError(t, resp, http.StatusBadRequest)
	})
}

// ---------------------------------------------------------------------
// POST /conversations/:id/members
// ---------------------------------------------------------------------

func TestAddMembers(t *testing.T) {
	t.Run("adds new members and returns only them", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")
		dave := createUser(t, "dave")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)

		resp := doRequest(t, app, http.MethodPost, membersPath(conv),
			map[string]any{"user_ids": []int{bob, carol, dave}}, authCookie(t, alice))

		added := decodeData[[]response.UserResponse](t, resp, http.StatusCreated)
		expectInts(t, "added", userIDs(added), sorted([]int{carol, dave}))
		expectInts(t, "members", memberIDs(t, conv), sorted([]int{alice, bob, carol, dave}))
	})

	invalid := []struct {
		name    string
		conv    func(f addFixture) int
		userIDs func(f addFixture) []int
		as      func(f addFixture) int
		want    int
	}{
		{"everyone is already a member",
			func(f addFixture) int { return f.group }, func(f addFixture) []int { return []int{f.bob} },
			func(f addFixture) int { return f.alice }, http.StatusBadRequest},
		{"empty user_ids",
			func(f addFixture) int { return f.group }, func(addFixture) []int { return []int{} },
			func(f addFixture) int { return f.alice }, http.StatusBadRequest},
		{"direct conversation",
			func(f addFixture) int { return f.direct }, func(f addFixture) []int { return []int{f.carol} },
			func(f addFixture) int { return f.alice }, http.StatusBadRequest},
		{"non-member adding people",
			func(f addFixture) int { return f.group }, func(f addFixture) []int { return []int{f.dave} },
			func(f addFixture) int { return f.carol }, http.StatusForbidden},
		{"user that doesn't exist",
			func(f addFixture) int { return f.group }, func(addFixture) []int { return []int{999999} },
			func(f addFixture) int { return f.alice }, http.StatusBadRequest},
		{"deleted user",
			func(f addFixture) int { return f.group }, func(f addFixture) []int { return []int{f.deleted} },
			func(f addFixture) int { return f.alice }, http.StatusBadRequest},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newAddFixture(t)
			before := tableCounts(t)

			resp := doRequest(t, app, http.MethodPost, membersPath(tt.conv(f)),
				map[string]any{"user_ids": tt.userIDs(f)}, authCookie(t, tt.as(f)))

			expectError(t, resp, tt.want)
			expectTableCountsUnchanged(t, before)
		})
	}

	t.Run("malformed JSON", func(t *testing.T) {
		app := setupApp(t)
		f := newAddFixture(t)

		resp := doRequest(t, app, http.MethodPost, membersPath(f.group), `{"user_ids": [`, authCookie(t, f.alice))

		expectError(t, resp, http.StatusBadRequest)
	})
}

type addFixture struct {
	alice, bob, carol, dave, deleted int
	group, direct                    int
}

func newAddFixture(t *testing.T) addFixture {
	t.Helper()

	var f addFixture
	f.alice = createUser(t, "alice")
	f.bob = createUser(t, "bob")
	f.carol = createUser(t, "carol")
	f.dave = createUser(t, "dave")
	f.deleted = createUser(t, "deleted")
	softDeleteUser(t, f.deleted)
	f.group = createConversation(t, "group", ptr("friends"), f.alice, f.bob)
	f.direct = createConversation(t, "direct", nil, f.alice, f.bob)
	return f
}

// ---------------------------------------------------------------------
// DELETE /conversations/:id/members/:uid
// ---------------------------------------------------------------------

func TestRemoveMember(t *testing.T) {
	t.Run("a member removes another member", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")
		conv := createConversation(t, "group", ptr("friends"), alice, bob, carol)
		createMessage(t, conv, bob, "bob's message")
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodDelete, memberPath(conv, bob), nil, authCookie(t, alice))

		expectNoContent(t, resp)
		expectInts(t, "members", memberIDs(t, conv), sorted([]int{alice, carol}))
		// bob's messages stay
		expectCountChange(t, before, map[string]int{"conversation_members": -1})
	})

	t.Run("a member can remove themselves (leave)", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)

		resp := doRequest(t, app, http.MethodDelete, memberPath(conv, alice), nil, authCookie(t, alice))

		expectNoContent(t, resp)
		expectInts(t, "members", memberIDs(t, conv), []int{bob})
	})

	invalid := []struct {
		name string
		path func(f removeFixture) string
		as   func(f removeFixture) int
		want int
	}{
		{"user who isn't a member", func(f removeFixture) string { return memberPath(f.group, f.carol) },
			func(f removeFixture) int { return f.alice }, http.StatusForbidden},
		{"requester isn't a member", func(f removeFixture) string { return memberPath(f.group, f.bob) },
			func(f removeFixture) int { return f.carol }, http.StatusForbidden},
		{"direct conversation", func(f removeFixture) string { return memberPath(f.direct, f.bob) },
			func(f removeFixture) int { return f.alice }, http.StatusBadRequest},
		{"non-numeric conversation id", func(f removeFixture) string { return memberPath("abc", f.bob) },
			func(f removeFixture) int { return f.alice }, http.StatusBadRequest},
		{"non-numeric member id", func(f removeFixture) string { return memberPath(f.group, "abc") },
			func(f removeFixture) int { return f.alice }, http.StatusBadRequest},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newRemoveFixture(t)
			before := tableCounts(t)

			resp := doRequest(t, app, http.MethodDelete, tt.path(f), nil, authCookie(t, tt.as(f)))

			expectError(t, resp, tt.want)
			expectTableCountsUnchanged(t, before)
		})
	}
}

type removeFixture struct {
	alice, bob, carol int
	group, direct     int
}

func newRemoveFixture(t *testing.T) removeFixture {
	t.Helper()

	var f removeFixture
	f.alice = createUser(t, "alice")
	f.bob = createUser(t, "bob")
	f.carol = createUser(t, "carol")
	f.group = createConversation(t, "group", ptr("friends"), f.alice, f.bob)
	f.direct = createConversation(t, "direct", nil, f.alice, f.bob)
	return f
}

// ---------------------------------------------------------------------
// PUT /conversations/:id/avatar
// ---------------------------------------------------------------------

func TestUpdateConversationAvatar(t *testing.T) {
	t.Run("sets a verified avatar the user owns", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)
		avatar := createObject(t, bob, "avatar", "verified", "image/png")

		resp := doRequest(t, app, http.MethodPut, convAvatarPath(conv),
			map[string]any{"avatar_id": avatar}, authCookie(t, bob))

		expectNoContent(t, resp)
		expectIntPtr(t, "avatar_id", getConversationRow(t, conv).AvatarID, &avatar)
	})

	t.Run("replacing the avatar marks the old one unattached", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)
		old := createObject(t, alice, "avatar", "attached", "image/png")
		setConversationAvatar(t, conv, old)
		replacement := createObject(t, bob, "avatar", "verified", "image/png")

		resp := doRequest(t, app, http.MethodPut, convAvatarPath(conv),
			map[string]any{"avatar_id": replacement}, authCookie(t, bob))

		expectNoContent(t, resp)
		expectIntPtr(t, "avatar_id", getConversationRow(t, conv).AvatarID, &replacement)
		if s := objectStatus(t, old); s != "unattached" {
			t.Errorf("old avatar status = %q, want unattached", s)
		}
	})

	t.Run("null removes the avatar", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)
		old := createObject(t, alice, "avatar", "attached", "image/png")
		setConversationAvatar(t, conv, old)

		resp := doRequest(t, app, http.MethodPut, convAvatarPath(conv),
			map[string]any{"avatar_id": nil}, authCookie(t, alice))

		expectNoContent(t, resp)
		expectIntPtr(t, "avatar_id", getConversationRow(t, conv).AvatarID, nil)
		if s := objectStatus(t, old); s != "unattached" {
			t.Errorf("old avatar status = %q, want unattached", s)
		}
	})

	t.Run("setting the current avatar again doesn't delete it", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "group", ptr("friends"), alice, bob)
		avatar := createObject(t, alice, "avatar", "verified", "image/png")
		setConversationAvatar(t, conv, avatar)

		resp := doRequest(t, app, http.MethodPut, convAvatarPath(conv),
			map[string]any{"avatar_id": avatar}, authCookie(t, alice))

		expectNoContent(t, resp)
		if s := objectStatus(t, avatar); s == "unattached" {
			t.Error("the avatar still in use was marked unattached")
		}
	})

	rejected := []struct {
		name   string
		conv   func(f avatarFixture) int
		object func(t *testing.T, f avatarFixture) any
		as     func(f avatarFixture) int
		want   int
	}{
		{"object owned by another user",
			func(f avatarFixture) int { return f.group },
			func(t *testing.T, f avatarFixture) any {
				return createObject(t, f.bob, "avatar", "verified", "image/png")
			},
			func(f avatarFixture) int { return f.alice }, http.StatusForbidden},
		{"attachment instead of avatar",
			func(f avatarFixture) int { return f.group },
			func(t *testing.T, f avatarFixture) any {
				return createObject(t, f.alice, "attachment", "verified", "image/png")
			},
			func(f avatarFixture) int { return f.alice }, http.StatusBadRequest},
		{"pending object",
			func(f avatarFixture) int { return f.group },
			func(t *testing.T, f avatarFixture) any {
				return createObject(t, f.alice, "avatar", "pending", "image/png")
			},
			func(f avatarFixture) int { return f.alice }, http.StatusBadRequest},
		{"rejected object",
			func(f avatarFixture) int { return f.group },
			func(t *testing.T, f avatarFixture) any {
				return createObject(t, f.alice, "avatar", "rejected", "image/png")
			},
			func(f avatarFixture) int { return f.alice }, http.StatusBadRequest},
		{"object that doesn't exist",
			func(f avatarFixture) int { return f.group },
			func(*testing.T, avatarFixture) any { return 999999 },
			func(f avatarFixture) int { return f.alice }, http.StatusBadRequest},
		{"direct conversation",
			func(f avatarFixture) int { return f.direct },
			func(t *testing.T, f avatarFixture) any {
				return createObject(t, f.alice, "avatar", "verified", "image/png")
			},
			func(f avatarFixture) int { return f.alice }, http.StatusBadRequest},
		{"non-member",
			func(f avatarFixture) int { return f.group },
			func(t *testing.T, f avatarFixture) any {
				return createObject(t, f.carol, "avatar", "verified", "image/png")
			},
			func(f avatarFixture) int { return f.carol }, http.StatusForbidden},
	}
	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newAvatarFixture(t)
			conv := tt.conv(f)
			before := getConversationRow(t, conv)
			object := tt.object(t, f)

			resp := doRequest(t, app, http.MethodPut, convAvatarPath(conv),
				map[string]any{"avatar_id": object}, authCookie(t, tt.as(f)))

			expectError(t, resp, tt.want)
			expectIntPtr(t, "avatar_id", getConversationRow(t, conv).AvatarID, before.AvatarID)
			if s := objectStatus(t, f.current); s != "attached" {
				t.Errorf("current avatar status changed to %q", s)
			}
		})
	}
}

type avatarFixture struct {
	alice, bob, carol int
	group, direct     int
	current           int // the group's current avatar
}

func newAvatarFixture(t *testing.T) avatarFixture {
	t.Helper()

	var f avatarFixture
	f.alice = createUser(t, "alice")
	f.bob = createUser(t, "bob")
	f.carol = createUser(t, "carol")
	f.group = createConversation(t, "group", ptr("friends"), f.alice, f.bob)
	f.direct = createConversation(t, "direct", nil, f.alice, f.bob)
	f.current = createObject(t, f.alice, "avatar", "attached", "image/png")
	setConversationAvatar(t, f.group, f.current)
	return f
}

// ---------------------------------------------------------------------
// DELETE /conversations/:id/messages   (clears history for the user only)
// ---------------------------------------------------------------------

func TestClearMessages(t *testing.T) {
	t.Run("hides existing messages for the user only", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		ids := createMessages(t, conv, bob, 3)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodDelete, convMessagesPath(conv), nil, authCookie(t, alice))

		expectNoContent(t, resp)
		expectIntPtr(t, "alice after_cursor", getMemberRow(t, conv, alice).AfterCursor, &ids[2])
		expectIntPtr(t, "bob after_cursor", getMemberRow(t, conv, bob).AfterCursor, nil)
		// nothing is actually deleted
		expectTableCountsUnchanged(t, before)
	})

	t.Run("empty conversation", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)

		resp := doRequest(t, app, http.MethodDelete, convMessagesPath(conv), nil, authCookie(t, alice))

		expectNoContent(t, resp)
		expectIntPtr(t, "after_cursor", getMemberRow(t, conv, alice).AfterCursor, nil)
	})

	t.Run("non-member", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		carol := createUser(t, "carol")
		conv := createConversation(t, "direct", nil, alice, bob)
		createMessage(t, conv, bob, "hi")

		resp := doRequest(t, app, http.MethodDelete, convMessagesPath(conv), nil, authCookie(t, carol))

		expectError(t, resp, http.StatusForbidden)
		expectIntPtr(t, "alice after_cursor", getMemberRow(t, conv, alice).AfterCursor, nil)
	})

	t.Run("non-numeric id", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodDelete, convMessagesPath("abc"), nil, authCookie(t, alice))

		expectError(t, resp, http.StatusBadRequest)
	})
}
