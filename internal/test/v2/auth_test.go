package v2

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"app/internal/model/response"

	"golang.org/x/crypto/bcrypt"
)

const (
	registerPath = "/api/v1/auth/register"
	loginPath    = "/api/v1/auth/login"
	refreshPath  = "/api/v1/auth/refresh"
	logoutPath   = "/api/v1/auth/logout"
)

// ---------------------------------------------------------------------
// POST /auth/register
// ---------------------------------------------------------------------

func TestRegister(t *testing.T) {
	t.Run("creates the user with a hashed password", func(t *testing.T) {
		app := setupApp(t)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, registerPath,
			map[string]any{"username": "Alice_1", "password": "password123"})

		expectStatus(t, resp, http.StatusCreated)
		expectCountChange(t, before, map[string]int{"users": 1})

		user := getUserRow(t, 1)
		if user.Username != "Alice_1" {
			t.Errorf("username = %q, want %q (stored as typed)", user.Username, "Alice_1")
		}
		if user.Password == "password123" {
			t.Fatal("password stored in plain text")
		}
		if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte("password123")); err != nil {
			t.Errorf("stored hash doesn't match the password: %v", err)
		}
		if user.AvatarID != nil || user.DeletedAt != nil {
			t.Errorf("new user should have no avatar and not be deleted: %+v", user)
		}
	})

	t.Run("accepts the boundary lengths", func(t *testing.T) {
		app := setupApp(t)

		for _, req := range []map[string]any{
			{"username": "abc", "password": strings.Repeat("p", 8)},                    // shortest
			{"username": strings.Repeat("u", 15), "password": strings.Repeat("p", 72)}, // longest
		} {
			resp := doRequest(t, app, http.MethodPost, registerPath, req)
			expectStatus(t, resp, http.StatusCreated)
		}
	})

	invalid := []struct {
		name string
		body any
		want int
	}{
		{"username too short", map[string]any{"username": "ab", "password": "password123"}, http.StatusBadRequest},
		{"username too long", map[string]any{"username": strings.Repeat("u", 16), "password": "password123"}, http.StatusBadRequest},
		{"username with a space", map[string]any{"username": "bad name", "password": "password123"}, http.StatusBadRequest},
		{"username with a dash", map[string]any{"username": "bad-name", "password": "password123"}, http.StatusBadRequest},
		{"username with non-ASCII letters", map[string]any{"username": "élodie", "password": "password123"}, http.StatusBadRequest},
		{"password too short", map[string]any{"username": "alice", "password": "1234567"}, http.StatusBadRequest},
		{"password too long", map[string]any{"username": "alice", "password": strings.Repeat("p", 73)}, http.StatusBadRequest},
		{"missing username", map[string]any{"password": "password123"}, http.StatusBadRequest},
		{"missing password", map[string]any{"username": "alice"}, http.StatusBadRequest},
		{"malformed JSON", `{"username": "alice",`, http.StatusBadRequest},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			before := tableCounts(t)

			resp := doRequest(t, app, http.MethodPost, registerPath, tt.body)

			expectError(t, resp, tt.want)
			expectTableCountsUnchanged(t, before)
		})
	}

	t.Run("username already taken", func(t *testing.T) {
		app := setupApp(t)
		createUser(t, "alice")
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, registerPath,
			map[string]any{"username": "alice", "password": "password123"})

		expectError(t, resp, http.StatusConflict)
		expectTableCountsUnchanged(t, before)
	})

	t.Run("username taken with different capitalisation", func(t *testing.T) {
		app := setupApp(t)
		createUser(t, "alice")
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, registerPath,
			map[string]any{"username": "ALICE", "password": "password123"})

		expectError(t, resp, http.StatusConflict)
		expectTableCountsUnchanged(t, before)
	})

	t.Run("username of a deleted account stays taken", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		softDeleteUser(t, alice)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, registerPath,
			map[string]any{"username": "alice", "password": "password123"})

		expectError(t, resp, http.StatusConflict)
		expectTableCountsUnchanged(t, before)
	})
}

// ---------------------------------------------------------------------
// POST /auth/login
// ---------------------------------------------------------------------

func TestLogin(t *testing.T) {
	t.Run("returns the user and sets both cookies", func(t *testing.T) {
		app := setupApp(t)
		alice := createUserWithPassword(t, "alice", "password123")

		resp := doRequest(t, app, http.MethodPost, loginPath,
			map[string]any{"username": "alice", "password": "password123"})

		user := decodeData[response.UserResponse](t, resp, http.StatusOK)
		if user.ID != alice || user.Username != "alice" {
			t.Errorf("user = %+v, want id %d alice", user, alice)
		}
		if user.AvatarID != nil {
			t.Errorf("avatar_id = %v, want nil", *user.AvatarID)
		}

		access := findCookie(resp, "access_token")
		refresh := findCookie(resp, "refresh_token")
		if access == nil || refresh == nil {
			t.Fatalf("missing cookies: %v", resp.Cookies)
		}
		for _, c := range []*http.Cookie{access, refresh} {
			if !c.HttpOnly {
				t.Errorf("%s cookie is not HttpOnly", c.Name)
			}
			if c.Path != "/" {
				t.Errorf("%s cookie path = %q, want /", c.Name, c.Path)
			}
			if c.SameSite != http.SameSiteLaxMode {
				t.Errorf("%s cookie SameSite = %v, want Lax", c.Name, c.SameSite)
			}
		}
		if access.MaxAge != int(cfg.AccessTokenDuration.Seconds()) {
			t.Errorf("access cookie MaxAge = %d, want %d", access.MaxAge, int(cfg.AccessTokenDuration.Seconds()))
		}
		if refresh.MaxAge != int(cfg.RefreshTokenDuration.Seconds()) {
			t.Errorf("refresh cookie MaxAge = %d, want %d", refresh.MaxAge, int(cfg.RefreshTokenDuration.Seconds()))
		}

		// the access token is valid and belongs to alice
		if sub := tokenSubject(t, access.Value); sub != alice {
			t.Errorf("access token sub = %d, want %d", sub, alice)
		}
		me := doRequest(t, app, http.MethodGet, "/api/v1/users/me", nil, access)
		expectStatus(t, me, http.StatusOK)

		// only the refresh token's hash is stored, with the right expiry
		rows := refreshTokenRows(t, alice)
		if len(rows) != 1 {
			t.Fatalf("refresh tokens = %d, want 1", len(rows))
		}
		if rows[0].TokenHash != hashToken(refresh.Value) {
			t.Error("stored refresh token hash doesn't match the cookie")
		}
		if rows[0].RotatedAt != nil {
			t.Error("new refresh token is already rotated")
		}
		within(t, "refresh token expires_at", rows[0].ExpiresAt, time.Now().Add(cfg.RefreshTokenDuration), 5*time.Second)
	})

	t.Run("username is case-insensitive", func(t *testing.T) {
		app := setupApp(t)
		createUserWithPassword(t, "alice", "password123")

		resp := doRequest(t, app, http.MethodPost, loginPath,
			map[string]any{"username": "ALICE", "password": "password123"})

		expectStatus(t, resp, http.StatusOK)
	})

	t.Run("each login adds a refresh token, for multiple devices", func(t *testing.T) {
		app := setupApp(t)
		alice := createUserWithPassword(t, "alice", "password123")

		for range 2 {
			resp := doRequest(t, app, http.MethodPost, loginPath,
				map[string]any{"username": "alice", "password": "password123"})
			expectStatus(t, resp, http.StatusOK)
		}

		if n := len(refreshTokenRows(t, alice)); n != 2 {
			t.Errorf("refresh tokens = %d, want 2", n)
		}
	})

	failures := []struct {
		name string
		body any
	}{
		{"wrong password", map[string]any{"username": "alice", "password": "wrongpassword"}},
		{"unknown username", map[string]any{"username": "nobody", "password": "password123"}},
		{"password with different capitalisation", map[string]any{"username": "alice", "password": "PASSWORD123"}},
		{"empty password", map[string]any{"username": "alice", "password": ""}},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			createUserWithPassword(t, "alice", "password123")
			before := tableCounts(t)

			resp := doRequest(t, app, http.MethodPost, loginPath, tt.body)

			expectError(t, resp, http.StatusBadRequest)
			if len(resp.Cookies) != 0 {
				t.Errorf("failed login set cookies: %v", resp.Cookies)
			}
			expectTableCountsUnchanged(t, before)
		})
	}

	t.Run("wrong password and unknown user give the same message", func(t *testing.T) {
		// Different messages tell an attacker which usernames exist.
		app := setupApp(t)
		createUserWithPassword(t, "alice", "password123")

		wrongPassword := expectError(t, doRequest(t, app, http.MethodPost, loginPath,
			map[string]any{"username": "alice", "password": "wrongpassword"}), http.StatusBadRequest)
		unknownUser := expectError(t, doRequest(t, app, http.MethodPost, loginPath,
			map[string]any{"username": "nobody", "password": "wrongpassword"}), http.StatusBadRequest)

		if wrongPassword.Message != unknownUser.Message {
			t.Errorf("messages differ: %q vs %q", wrongPassword.Message, unknownUser.Message)
		}
	})

	t.Run("deleted account cannot log in", func(t *testing.T) {
		app := setupApp(t)
		alice := createUserWithPassword(t, "alice", "password123")
		softDeleteUser(t, alice)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, loginPath,
			map[string]any{"username": "alice", "password": "password123"})

		expectError(t, resp, http.StatusBadRequest)
		if len(resp.Cookies) != 0 {
			t.Errorf("login of a deleted account set cookies")
		}
		expectTableCountsUnchanged(t, before)
	})

	t.Run("malformed JSON", func(t *testing.T) {
		app := setupApp(t)

		resp := doRequest(t, app, http.MethodPost, loginPath, `{"username":`)

		expectError(t, resp, http.StatusBadRequest)
	})
}

// ---------------------------------------------------------------------
// POST /auth/refresh
// ---------------------------------------------------------------------

func TestRefresh(t *testing.T) {
	refreshCookie := func(token string) *http.Cookie {
		return &http.Cookie{Name: "refresh_token", Value: token}
	}

	t.Run("rotates the refresh token and issues a new access token", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		old := insertRefreshToken(t, alice, time.Now().Add(time.Hour), nil)

		resp := doRequest(t, app, http.MethodPost, refreshPath, nil, refreshCookie(old))

		expectNoContent(t, resp)

		access := findCookie(resp, "access_token")
		refresh := findCookie(resp, "refresh_token")
		if access == nil || refresh == nil {
			t.Fatalf("missing cookies: %v", resp.Cookies)
		}
		if refresh.Value == old {
			t.Error("refresh token was not rotated")
		}
		if sub := tokenSubject(t, access.Value); sub != alice {
			t.Errorf("new access token sub = %d, want %d", sub, alice)
		}

		rows := refreshTokenRows(t, alice)
		if len(rows) != 2 {
			t.Fatalf("refresh tokens = %d, want 2 (old, kept for the grace period, and new)", len(rows))
		}
		if rows[0].TokenHash != hashToken(old) || rows[0].RotatedAt == nil {
			t.Errorf("old token should be marked rotated: %+v", rows[0])
		}
		if rows[1].TokenHash != hashToken(refresh.Value) || rows[1].RotatedAt != nil {
			t.Errorf("new token row doesn't match the new cookie: %+v", rows[1])
		}
	})

	t.Run("old token still works within the 30 second grace period", func(t *testing.T) {
		// Two tabs refreshing at the same time both send the old token.
		app := setupApp(t)
		alice := createUser(t, "alice")
		old := insertRefreshToken(t, alice, time.Now().Add(time.Hour), ptr(time.Now().Add(-10*time.Second)))

		resp := doRequest(t, app, http.MethodPost, refreshPath, nil, refreshCookie(old))

		expectNoContent(t, resp)
	})

	failures := []struct {
		name  string
		token func(t *testing.T, userID int) string
	}{
		{"no refresh cookie", func(*testing.T, int) string { return "" }},
		{"unknown token", func(*testing.T, int) string { return "not-a-stored-token" }},
		{"expired token", func(t *testing.T, userID int) string {
			return insertRefreshToken(t, userID, time.Now().Add(-time.Minute), nil)
		}},
		{"token rotated more than 30 seconds ago", func(t *testing.T, userID int) string {
			return insertRefreshToken(t, userID, time.Now().Add(time.Hour), ptr(time.Now().Add(-31*time.Second)))
		}},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			token := tt.token(t, alice)
			before := tableCounts(t)

			var cookie *http.Cookie
			if token != "" {
				cookie = refreshCookie(token)
			}
			resp := doRequest(t, app, http.MethodPost, refreshPath, nil, cookie)

			expectError(t, resp, http.StatusUnauthorized)
			if findCookie(resp, "access_token") != nil {
				t.Error("failed refresh set an access token")
			}
			expectTableCountsUnchanged(t, before)
		})
	}

	t.Run("token is unusable after logout", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		token := insertRefreshToken(t, alice, time.Now().Add(time.Hour), nil)

		expectNoContent(t, doRequest(t, app, http.MethodPost, logoutPath, nil,
			authCookie(t, alice), refreshCookie(token)))

		resp := doRequest(t, app, http.MethodPost, refreshPath, nil, refreshCookie(token))
		expectError(t, resp, http.StatusUnauthorized)
	})
}

// ---------------------------------------------------------------------
// POST /auth/logout
// ---------------------------------------------------------------------

func TestLogout(t *testing.T) {
	t.Run("deletes only this device's refresh token and clears cookies", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		thisDevice := insertRefreshToken(t, alice, time.Now().Add(time.Hour), nil)
		otherDevice := insertRefreshToken(t, alice, time.Now().Add(time.Hour), nil)
		insertRefreshToken(t, bob, time.Now().Add(time.Hour), nil)

		resp := doRequest(t, app, http.MethodPost, logoutPath, nil,
			authCookie(t, alice), &http.Cookie{Name: "refresh_token", Value: thisDevice})

		expectNoContent(t, resp)

		rows := refreshTokenRows(t, alice)
		if len(rows) != 1 || rows[0].TokenHash != hashToken(otherDevice) {
			t.Errorf("alice's remaining tokens = %+v, want only the other device's", rows)
		}
		if n := len(refreshTokenRows(t, bob)); n != 1 {
			t.Errorf("bob's tokens = %d, want 1 (untouched)", n)
		}

		for _, name := range []string{"access_token", "refresh_token"} {
			c := findCookie(resp, name)
			if c == nil {
				t.Errorf("%s cookie not cleared", name)
				continue
			}
			if c.Value != "" || c.MaxAge >= 0 {
				t.Errorf("%s cookie not cleared: value %q, MaxAge %d", name, c.Value, c.MaxAge)
			}
		}
	})

	t.Run("without a refresh cookie it still succeeds and deletes nothing", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		insertRefreshToken(t, alice, time.Now().Add(time.Hour), nil)
		before := tableCounts(t)

		resp := doRequest(t, app, http.MethodPost, logoutPath, nil, authCookie(t, alice))

		expectNoContent(t, resp)
		expectTableCountsUnchanged(t, before)
	})
}
