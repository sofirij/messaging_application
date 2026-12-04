package v2

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// protectedRoutes lists every route behind the JWT middleware. When you add
// a route, add it here so it gets the auth checks below for free.
var protectedRoutes = []struct {
	method string
	path   string
	body   any
}{
	{http.MethodPost, "/api/v1/auth/logout", nil},

	{http.MethodGet, "/api/v1/users/me", nil},
	{http.MethodDelete, "/api/v1/users/me", nil},
	{http.MethodPut, "/api/v1/users/me/avatar", map[string]any{"avatar_id": nil}},
	{http.MethodPut, "/api/v1/users/me/username", map[string]any{"username": "newname"}},
	{http.MethodGet, "/api/v1/users/search?q=a", nil},

	{http.MethodGet, "/api/v1/conversations", nil},
	{http.MethodPost, "/api/v1/conversations", map[string]any{"type": "group", "name": "group", "user_ids": []int{2}}},
	{http.MethodGet, "/api/v1/conversations/1", nil},
	{http.MethodDelete, "/api/v1/conversations/1", nil},
	{http.MethodGet, "/api/v1/conversations/1/messages", nil},
	{http.MethodPost, "/api/v1/conversations/1/messages", map[string]any{"body": "hello"}},
	{http.MethodGet, "/api/v1/conversations/1/members", nil},
	{http.MethodPost, "/api/v1/conversations/1/members", map[string]any{"user_ids": []int{3}}},
	{http.MethodPut, "/api/v1/conversations/1/name", map[string]any{"name": "new name"}},
	{http.MethodPut, "/api/v1/conversations/1/avatar", map[string]any{"avatar_id": nil}},
	{http.MethodDelete, "/api/v1/conversations/1/messages", nil},
	{http.MethodDelete, "/api/v1/conversations/1/members/2", nil},

	{http.MethodPatch, "/api/v1/messages/1", map[string]any{"body": "edited"}},
	{http.MethodDelete, "/api/v1/messages/1", nil},

	{http.MethodGet, "/api/v1/objects/1", nil},
	{http.MethodPost, objectUploadPath, map[string]any{"filename": "a.png", "declared_type": "image/png", "declared_size": 10, "purpose": "avatar"}},
	{http.MethodPost, "/api/v1/objects/1/verify", nil},

	{http.MethodGet, "/api/v1/ws/ticket", nil},
}

func TestProtectedRoutesRejectBadTokens(t *testing.T) {
	// A key pair the server doesn't know.
	_, foreignKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	badTokens := []struct {
		name   string
		cookie func(t *testing.T, userID int) *http.Cookie
	}{
		{"no cookie", func(*testing.T, int) *http.Cookie { return nil }},
		{"empty token", func(*testing.T, int) *http.Cookie {
			return &http.Cookie{Name: "access_token", Value: ""}
		}},
		{"not a JWT", func(*testing.T, int) *http.Cookie {
			return &http.Cookie{Name: "access_token", Value: "not-a-jwt"}
		}},
		{"expired", expiredAuthCookie},
		{"signed with another key", func(t *testing.T, userID int) *http.Cookie {
			return rawTokenCookie(t, jwt.SigningMethodEdDSA, foreignKey, jwt.MapClaims{
				"sub": userID, "exp": time.Now().Add(time.Hour).Unix(),
			})
		}},
		{"HS256 signed with the public key (algorithm confusion)", func(t *testing.T, userID int) *http.Cookie {
			return rawTokenCookie(t, jwt.SigningMethodHS256, []byte(cfg.JWTPublicKey), jwt.MapClaims{
				"sub": userID, "exp": time.Now().Add(time.Hour).Unix(),
			})
		}},
		{"no sub claim", func(t *testing.T, _ int) *http.Cookie {
			return rawTokenCookie(t, jwt.SigningMethodEdDSA, cfg.JWTPrivateKey, jwt.MapClaims{
				"exp": time.Now().Add(time.Hour).Unix(),
			})
		}},
		{"non-numeric sub claim", func(t *testing.T, _ int) *http.Cookie {
			return rawTokenCookie(t, jwt.SigningMethodEdDSA, cfg.JWTPrivateKey, jwt.MapClaims{
				"sub": "1", "exp": time.Now().Add(time.Hour).Unix(),
			})
		}},
		{"refresh cookie instead of access cookie", func(t *testing.T, userID int) *http.Cookie {
			c := authCookie(t, userID)
			c.Name = "refresh_token"
			return c
		}},
	}

	app := setupApp(t)

	// Realistic data behind every route, so a route that skipped auth
	// would have something to act on.
	alice := createUser(t, "alice")
	bob := createUser(t, "bob")
	createUser(t, "carol")
	conv := createConversation(t, "group", ptr("group"), alice, bob)
	createMessage(t, conv, alice, "hello")
	createObject(t, alice, "avatar", "verified", "image/png")

	for _, route := range protectedRoutes {
		for _, bad := range badTokens {
			t.Run(route.method+" "+route.path+"/"+bad.name, func(t *testing.T) {
				before := tableCounts(t)

				resp := doRequest(t, app, route.method, route.path, route.body, bad.cookie(t, alice))

				expectError(t, resp, http.StatusUnauthorized)
				expectTableCountsUnchanged(t, before)
			})
		}
	}
}

func rawTokenCookie(t *testing.T, method jwt.SigningMethod, key any, claims jwt.MapClaims) *http.Cookie {
	t.Helper()

	token, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return &http.Cookie{Name: "access_token", Value: token}
}
