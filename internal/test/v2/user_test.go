package v2

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"app/internal/model/response"
)

const (
	mePath         = "/api/v1/users/me"
	myAvatarPath   = "/api/v1/users/me/avatar"
	myUsernamePath = "/api/v1/users/me/username"
)

func searchPath(q string) string {
	return "/api/v1/users/search?q=" + url.QueryEscape(q)
}

// ---------------------------------------------------------------------
// GET /users/me
// ---------------------------------------------------------------------

func TestGetMe(t *testing.T) {
	app := setupApp(t)
	alice := createUser(t, "alice")
	createUser(t, "bob")
	avatar := createObject(t, alice, "avatar", "verified", "image/png")
	setUserAvatar(t, alice, avatar)

	resp := doRequest(t, app, http.MethodGet, mePath, nil, authCookie(t, alice))

	user := decodeData[response.UserResponse](t, resp, http.StatusOK)
	if user.ID != alice || user.Username != "alice" {
		t.Errorf("user = %+v, want alice", user)
	}
	expectIntPtr(t, "avatar_id", user.AvatarID, &avatar)
	if user.IsOnline {
		t.Error("is_online = true without a WebSocket connection")
	}
	if user.CreatedAt.IsZero() {
		t.Error("created_at is missing")
	}
}

// ---------------------------------------------------------------------
// DELETE /users/me
// ---------------------------------------------------------------------

func TestDeleteMe(t *testing.T) {
	t.Run("marks the user deleted, signs out every device and clears cookies", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		insertRefreshToken(t, alice, time.Now().Add(time.Hour), nil)
		insertRefreshToken(t, alice, time.Now().Add(time.Hour), nil)
		insertRefreshToken(t, bob, time.Now().Add(time.Hour), nil)

		resp := doRequest(t, app, http.MethodDelete, mePath, nil, authCookie(t, alice))

		expectNoContent(t, resp)
		if getUserRow(t, alice).DeletedAt == nil {
			t.Error("deleted_at not set")
		}
		if getUserRow(t, bob).DeletedAt != nil {
			t.Error("another user was deleted")
		}
		if n := len(refreshTokenRows(t, alice)); n != 0 {
			t.Errorf("alice still has %d refresh tokens", n)
		}
		if n := len(refreshTokenRows(t, bob)); n != 1 {
			t.Errorf("bob's refresh tokens = %d, want 1", n)
		}
		for _, name := range []string{"access_token", "refresh_token"} {
			if c := findCookie(resp, name); c == nil || c.MaxAge >= 0 {
				t.Errorf("%s cookie not cleared", name)
			}
		}
	})

	t.Run("deleting twice keeps the original deletion time", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		expectNoContent(t, doRequest(t, app, http.MethodDelete, mePath, nil, authCookie(t, alice)))
		first := getUserRow(t, alice).DeletedAt

		time.Sleep(10 * time.Millisecond)
		expectNoContent(t, doRequest(t, app, http.MethodDelete, mePath, nil, authCookie(t, alice)))
		second := getUserRow(t, alice).DeletedAt

		if first == nil || second == nil || !first.Equal(*second) {
			t.Errorf("deleted_at changed: %v -> %v", first, second)
		}
	})

	t.Run("keeps the user's conversations and messages for the other members", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		createMessage(t, conv, alice, "hi")
		before := tableCounts(t)

		expectNoContent(t, doRequest(t, app, http.MethodDelete, mePath, nil, authCookie(t, alice)))

		expectTableCountsUnchanged(t, before)
	})
}

// ---------------------------------------------------------------------
// PUT /users/me/username
// ---------------------------------------------------------------------

func TestUpdateUsername(t *testing.T) {
	t.Run("changes the username", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPut, myUsernamePath,
			map[string]any{"username": "alice_new"}, authCookie(t, alice))

		expectNoContent(t, resp)
		if got := getUserRow(t, alice).Username; got != "alice_new" {
			t.Errorf("username = %q, want alice_new", got)
		}
	})

	t.Run("changing only the capitalisation of your own name is allowed", func(t *testing.T) {
		// The case-insensitive duplicate check shouldn't count your own row.
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPut, myUsernamePath,
			map[string]any{"username": "Alice"}, authCookie(t, alice))

		expectNoContent(t, resp)
		if got := getUserRow(t, alice).Username; got != "Alice" {
			t.Errorf("username = %q, want Alice", got)
		}
	})

	invalid := []struct {
		name     string
		username any
		want     int
	}{
		{"too short", "ab", http.StatusBadRequest},
		{"too long", strings.Repeat("u", 16), http.StatusBadRequest},
		{"invalid characters", "bad name!", http.StatusBadRequest},
		{"empty", "", http.StatusBadRequest},
		{"taken by another user", "bob", http.StatusConflict},
		{"taken with different capitalisation", "BOB", http.StatusConflict},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			createUser(t, "bob")

			resp := doRequest(t, app, http.MethodPut, myUsernamePath,
				map[string]any{"username": tt.username}, authCookie(t, alice))

			expectError(t, resp, tt.want)
			if got := getUserRow(t, alice).Username; got != "alice" {
				t.Errorf("username changed to %q", got)
			}
		})
	}

	t.Run("malformed JSON", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPut, myUsernamePath, `{"username":`, authCookie(t, alice))

		expectError(t, resp, http.StatusBadRequest)
		if got := getUserRow(t, alice).Username; got != "alice" {
			t.Errorf("username changed to %q", got)
		}
	})
}

// ---------------------------------------------------------------------
// PUT /users/me/avatar
// ---------------------------------------------------------------------

func TestUpdateMyAvatar(t *testing.T) {
	t.Run("sets a verified avatar the user owns", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		avatar := createObject(t, alice, "avatar", "verified", "image/png")

		resp := doRequest(t, app, http.MethodPut, myAvatarPath,
			map[string]any{"avatar_id": avatar}, authCookie(t, alice))

		expectNoContent(t, resp)
		expectIntPtr(t, "avatar_id", getUserRow(t, alice).AvatarID, &avatar)
		if s := objectStatus(t, avatar); s == "unattached" || s == "deleted" || s == "rejected" {
			t.Errorf("new avatar status = %q", s)
		}
	})

	t.Run("replacing the avatar marks the old one unattached", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		old := createObject(t, alice, "avatar", "attached", "image/png")
		setUserAvatar(t, alice, old)
		replacement := createObject(t, alice, "avatar", "verified", "image/jpeg")

		resp := doRequest(t, app, http.MethodPut, myAvatarPath,
			map[string]any{"avatar_id": replacement}, authCookie(t, alice))

		expectNoContent(t, resp)
		expectIntPtr(t, "avatar_id", getUserRow(t, alice).AvatarID, &replacement)
		if s := objectStatus(t, old); s != "unattached" {
			t.Errorf("old avatar status = %q, want unattached", s)
		}
	})

	t.Run("null removes the avatar and marks it unattached", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		old := createObject(t, alice, "avatar", "attached", "image/png")
		setUserAvatar(t, alice, old)

		resp := doRequest(t, app, http.MethodPut, myAvatarPath,
			map[string]any{"avatar_id": nil}, authCookie(t, alice))

		expectNoContent(t, resp)
		expectIntPtr(t, "avatar_id", getUserRow(t, alice).AvatarID, nil)
		if s := objectStatus(t, old); s != "unattached" {
			t.Errorf("old avatar status = %q, want unattached", s)
		}
	})

	t.Run("setting the current avatar again doesn't delete it", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		avatar := createObject(t, alice, "avatar", "verified", "image/png")
		setUserAvatar(t, alice, avatar)

		resp := doRequest(t, app, http.MethodPut, myAvatarPath,
			map[string]any{"avatar_id": avatar}, authCookie(t, alice))

		expectNoContent(t, resp)
		expectIntPtr(t, "avatar_id", getUserRow(t, alice).AvatarID, &avatar)
		if s := objectStatus(t, avatar); s == "unattached" {
			t.Error("the avatar still in use was marked unattached")
		}
	})

	rejected := []struct {
		name   string
		object func(t *testing.T, alice, bob int) int
		want   int
	}{
		{"object owned by another user", func(t *testing.T, _, bob int) int {
			return createObject(t, bob, "avatar", "verified", "image/png")
		}, http.StatusForbidden},
		{"attachment instead of avatar", func(t *testing.T, alice, _ int) int {
			return createObject(t, alice, "attachment", "verified", "image/png")
		}, http.StatusBadRequest},
		{"pending object", func(t *testing.T, alice, _ int) int {
			return createObject(t, alice, "avatar", "pending", "image/png")
		}, http.StatusBadRequest},
		{"rejected object", func(t *testing.T, alice, _ int) int {
			return createObject(t, alice, "avatar", "rejected", "image/png")
		}, http.StatusBadRequest},
		{"deleted object", func(t *testing.T, alice, _ int) int {
			return createObject(t, alice, "avatar", "deleted", "image/png")
		}, http.StatusBadRequest},
		{"object that doesn't exist", func(*testing.T, int, int) int { return 999999 }, http.StatusBadRequest},
	}
	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			bob := createUser(t, "bob")
			current := createObject(t, alice, "avatar", "attached", "image/png")
			setUserAvatar(t, alice, current)
			object := tt.object(t, alice, bob)

			resp := doRequest(t, app, http.MethodPut, myAvatarPath,
				map[string]any{"avatar_id": object}, authCookie(t, alice))

			expectError(t, resp, tt.want)
			expectIntPtr(t, "avatar_id", getUserRow(t, alice).AvatarID, &current)
			if s := objectStatus(t, current); s != "attached" {
				t.Errorf("current avatar status changed to %q", s)
			}
		})
	}

	t.Run("malformed JSON", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPut, myAvatarPath, `{"avatar_id":`, authCookie(t, alice))

		expectError(t, resp, http.StatusBadRequest)
	})
}

// ---------------------------------------------------------------------
// GET /users/search
// ---------------------------------------------------------------------

func TestSearchUsers(t *testing.T) {
	usernames := func(users []response.UserResponse) []string {
		names := make([]string, len(users))
		for i, u := range users {
			names[i] = u.Username
		}
		slices.Sort(names)
		return names
	}

	t.Run("matches part of the username, ignoring case", func(t *testing.T) {
		app := setupApp(t)
		me := createUser(t, "me")
		createUser(t, "Alice")
		createUser(t, "malice")
		createUser(t, "bob")

		resp := doRequest(t, app, http.MethodGet, searchPath("ALI"), nil, authCookie(t, me))

		users := decodeData[[]response.UserResponse](t, resp, http.StatusOK)
		if got := usernames(users); !slices.Equal(got, []string{"Alice", "malice"}) {
			t.Errorf("results = %v, want [Alice malice]", got)
		}
	})

	t.Run("no match returns an empty list, not null", func(t *testing.T) {
		app := setupApp(t)
		me := createUser(t, "me")

		resp := doRequest(t, app, http.MethodGet, searchPath("zzz"), nil, authCookie(t, me))

		expectStatus(t, resp, http.StatusOK)
		if raw := rawData(t, resp); raw != "[]" {
			t.Errorf("data = %s, want []", raw)
		}
	})

	t.Run("deleted users are not returned", func(t *testing.T) {
		app := setupApp(t)
		me := createUser(t, "me")
		alice := createUser(t, "alice")
		softDeleteUser(t, alice)
		createUser(t, "alicia")

		resp := doRequest(t, app, http.MethodGet, searchPath("ali"), nil, authCookie(t, me))

		users := decodeData[[]response.UserResponse](t, resp, http.StatusOK)
		if got := usernames(users); !slices.Equal(got, []string{"alicia"}) {
			t.Errorf("results = %v, want [alicia]", got)
		}
	})

	t.Run("underscore and percent are matched literally", func(t *testing.T) {
		// In SQL LIKE, _ and % are wildcards, so "_" would match everyone.
		app := setupApp(t)
		me := createUser(t, "me")
		createUser(t, "a_b")
		createUser(t, "abc")

		resp := doRequest(t, app, http.MethodGet, searchPath("_"), nil, authCookie(t, me))

		users := decodeData[[]response.UserResponse](t, resp, http.StatusOK)
		if got := usernames(users); !slices.Equal(got, []string{"a_b"}) {
			t.Errorf("results = %v, want [a_b]", got)
		}
	})

	t.Run("returns at most 100 users", func(t *testing.T) {
		app := setupApp(t)
		me := createUser(t, "me")
		for i := range 101 {
			createUser(t, fmt.Sprintf("user%03d", i))
		}

		resp := doRequest(t, app, http.MethodGet, searchPath("user"), nil, authCookie(t, me))

		users := decodeData[[]response.UserResponse](t, resp, http.StatusOK)
		if len(users) != 100 {
			t.Errorf("results = %d, want 100", len(users))
		}
	})
}
