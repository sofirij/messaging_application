package v2

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

// renameFixture is the starting state every rename case runs against.
type renameFixture struct {
	alice, bob, carol int // carol is not in the group

	group  int // group "old name" with alice and bob, with an avatar
	direct int // direct conversation between alice and bob
	other  int // group "other group" with bob and carol, must never change
	avatar int
}

func newRenameFixture(t *testing.T) renameFixture {
	t.Helper()

	var f renameFixture
	f.alice = createUser(t, "alice")
	f.bob = createUser(t, "bob")
	f.carol = createUser(t, "carol")

	f.group = createConversation(t, "group", ptr("old name"), f.alice, f.bob)
	f.direct = createConversation(t, "direct", nil, f.alice, f.bob)
	f.other = createConversation(t, "group", ptr("other group"), f.bob, f.carol)

	f.avatar = createObject(t, f.alice, "avatar", "attached", "image/png")
	setConversationAvatar(t, f.group, f.avatar)

	return f
}

func renamePath(conversationID any) string {
	return fmt.Sprintf("/api/v1/conversations/%v/name", conversationID)
}

func TestConversationRename(t *testing.T) {
	tests := []struct {
		name string

		// cookie returns the auth cookie to send, or nil for none.
		cookie func(t *testing.T, f renameFixture) *http.Cookie
		// path returns the request path; defaults to renaming f.group.
		path func(f renameFixture) string
		body any

		wantStatus int
		// target is the conversation whose row is checked afterwards;
		// defaults to f.group.
		target func(f renameFixture) int
		// wantName is the target's name after the request.
		wantName *string
	}{
		// ----- success -----
		{
			name:       "member renames group",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			body:       map[string]any{"name": "new name"},
			wantStatus: http.StatusNoContent,
			wantName:   ptr("new name"),
		},
		{
			name:       "member who did not create the group can rename it",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.bob) },
			body:       map[string]any{"name": "bob's name"},
			wantStatus: http.StatusNoContent,
			wantName:   ptr("bob's name"),
		},

		// ----- auth -----
		{
			name:       "no auth cookie",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return nil },
			body:       map[string]any{"name": "new name"},
			wantStatus: http.StatusUnauthorized,
			wantName:   ptr("old name"),
		},
		{
			name:       "expired access token",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return expiredAuthCookie(t, f.alice) },
			body:       map[string]any{"name": "new name"},
			wantStatus: http.StatusUnauthorized,
			wantName:   ptr("old name"),
		},
		{
			name: "malformed access token",
			cookie: func(t *testing.T, f renameFixture) *http.Cookie {
				return &http.Cookie{Name: "access_token", Value: "not-a-jwt"}
			},
			body:       map[string]any{"name": "new name"},
			wantStatus: http.StatusUnauthorized,
			wantName:   ptr("old name"),
		},

		// ----- access -----
		{
			name:       "non-member cannot rename",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.carol) },
			body:       map[string]any{"name": "hijacked"},
			wantStatus: http.StatusForbidden,
			wantName:   ptr("old name"),
		},
		{
			// Returns 403 rather than 404 so non-members can't probe which ids exist.
			name:       "conversation does not exist",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			path:       func(f renameFixture) string { return renamePath(999999) },
			body:       map[string]any{"name": "new name"},
			wantStatus: http.StatusForbidden,
			wantName:   ptr("old name"),
		},

		// ----- invalid requests -----
		{
			name:       "non-numeric conversation id",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			path:       func(f renameFixture) string { return renamePath("abc") },
			body:       map[string]any{"name": "new name"},
			wantStatus: http.StatusBadRequest,
			wantName:   ptr("old name"),
		},
		{
			name:       "direct conversations cannot be renamed",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			path:       func(f renameFixture) string { return renamePath(f.direct) },
			body:       map[string]any{"name": "new name"},
			wantStatus: http.StatusBadRequest,
			target:     func(f renameFixture) int { return f.direct },
			wantName:   nil,
		},
		{
			name:       "malformed JSON body",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			body:       `{"name": `,
			wantStatus: http.StatusBadRequest,
			wantName:   ptr("old name"),
		},

		// ----- name validation: same rule as creating a group (at least 3 characters) -----
		{
			name:       "missing name field",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			body:       map[string]any{},
			wantStatus: http.StatusBadRequest,
			wantName:   ptr("old name"),
		},
		{
			name:       "empty name",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			body:       map[string]any{"name": ""},
			wantStatus: http.StatusBadRequest,
			wantName:   ptr("old name"),
		},
		{
			name:       "whitespace-only name",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			body:       map[string]any{"name": "     "},
			wantStatus: http.StatusBadRequest,
			wantName:   ptr("old name"),
		},
		{
			name:       "name shorter than 3 characters",
			cookie:     func(t *testing.T, f renameFixture) *http.Cookie { return authCookie(t, f.alice) },
			body:       map[string]any{"name": "ab"},
			wantStatus: http.StatusBadRequest,
			wantName:   ptr("old name"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newRenameFixture(t)

			path := renamePath(f.group)
			if tt.path != nil {
				path = tt.path(f)
			}
			target := f.group
			if tt.target != nil {
				target = tt.target(f)
			}

			targetBefore := getConversationRow(t, target)
			otherBefore := getConversationRow(t, f.other)
			countsBefore := tableCounts(t)

			resp := doRequest(t, app, http.MethodPut, path, tt.body, tt.cookie(t, f))

			// response
			if tt.wantStatus >= 400 {
				expectError(t, resp, tt.wantStatus)
			} else {
				expectStatus(t, resp, tt.wantStatus)
				if len(resp.Body) != 0 {
					t.Errorf("204 response has a body: %s", resp.Body)
				}
			}

			// the target's name is what we expect, and nothing else on it changed
			targetAfter := getConversationRow(t, target)
			if derefOr(targetAfter.Name, "<nil>") != derefOr(tt.wantName, "<nil>") {
				t.Errorf("name = %q, want %q",
					derefOr(targetAfter.Name, "<nil>"), derefOr(tt.wantName, "<nil>"))
			}
			targetAfter.Name = targetBefore.Name
			if !reflect.DeepEqual(targetAfter, targetBefore) {
				t.Errorf("other fields of conversation %d changed:\nbefore %+v\nafter  %+v",
					target, targetBefore, targetAfter)
			}

			// a conversation the request had nothing to do with is untouched
			otherAfter := getConversationRow(t, f.other)
			if !reflect.DeepEqual(otherAfter, otherBefore) {
				t.Errorf("unrelated conversation changed:\nbefore %+v\nafter  %+v", otherBefore, otherAfter)
			}

			// renaming never adds or removes rows anywhere
			expectTableCountsUnchanged(t, countsBefore)
		})
	}
}
