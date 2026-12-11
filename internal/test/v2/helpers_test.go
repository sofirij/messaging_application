package v2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"app/internal/model/response"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// =====================================================================
// Fixtures: insert rows directly, skipping the API, so each test only
// goes through the route it's actually testing.
// =====================================================================

// createUser inserts a user and returns its id. Its password can't be used
// to log in; use createUserWithPassword for that.
func createUser(t *testing.T, username string) int {
	t.Helper()

	var id int
	err := dbPool.QueryRow(context.Background(),
		`INSERT INTO users (username, password) VALUES ($1, 'unused') RETURNING id`,
		username,
	).Scan(&id)
	if err != nil {
		t.Fatalf("create user %q: %v", username, err)
	}

	return id
}

// createUserWithPassword inserts a user whose password works with /auth/login.
func createUserWithPassword(t *testing.T, username, password string) int {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	var id int
	err = dbPool.QueryRow(context.Background(),
		`INSERT INTO users (username, password) VALUES ($1, $2) RETURNING id`,
		username, string(hash),
	).Scan(&id)
	if err != nil {
		t.Fatalf("create user %q: %v", username, err)
	}

	return id
}

// softDeleteUser marks a user as deleted, as DELETE /users/me does.
func softDeleteUser(t *testing.T, userID int) {
	t.Helper()
	execSQL(t, `UPDATE users SET deleted_at = NOW() WHERE id = $1`, userID)
}

func setUserAvatar(t *testing.T, userID, objectID int) {
	t.Helper()
	execSQL(t, `UPDATE users SET avatar_id = $1 WHERE id = $2`, objectID, userID)
}

// createConversation inserts a conversation created by the first member,
// with every given user as a member.
func createConversation(t *testing.T, convType string, name *string, members ...int) int {
	t.Helper()

	if len(members) == 0 {
		t.Fatal("createConversation needs at least one member")
	}

	ctx := context.Background()

	var id int
	err := dbPool.QueryRow(ctx,
		`INSERT INTO conversations (type, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
		convType, name, members[0],
	).Scan(&id)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	for _, userID := range members {
		addMember(t, id, userID)
	}

	return id
}

func addMember(t *testing.T, conversationID, userID int) {
	t.Helper()
	execSQL(t, `INSERT INTO conversation_members (conversation_id, user_id) VALUES ($1, $2)`,
		conversationID, userID)
}

// softDeleteMember hides a conversation for one member, as
// DELETE /conversations/:id does.
func softDeleteMember(t *testing.T, conversationID, userID int) {
	t.Helper()
	execSQL(t, `UPDATE conversation_members SET deleted_at = NOW(), last_message_read = NULL
		WHERE conversation_id = $1 AND user_id = $2`, conversationID, userID)
}

func setLastMessageRead(t *testing.T, conversationID, userID, messageID int) {
	t.Helper()
	execSQL(t, `UPDATE conversation_members SET last_message_read = $1
		WHERE conversation_id = $2 AND user_id = $3`, messageID, conversationID, userID)
}

// setAfterCursor clears a member's history up to and including messageID,
// as DELETE /conversations/:id/messages does.
func setAfterCursor(t *testing.T, conversationID, userID, messageID int) {
	t.Helper()
	execSQL(t, `UPDATE conversation_members SET after_cursor = $1
		WHERE conversation_id = $2 AND user_id = $3`, messageID, conversationID, userID)
}

func setConversationAvatar(t *testing.T, conversationID, objectID int) {
	t.Helper()
	execSQL(t, `UPDATE conversations SET avatar_id = $1 WHERE id = $2`, objectID, conversationID)
}

// createMessage inserts a message and returns its id.
func createMessage(t *testing.T, conversationID, senderID int, body string) int {
	t.Helper()
	return createMessageFull(t, conversationID, senderID, &body, nil)
}

// createMessageFull inserts a message with an optional body and reply.
func createMessageFull(t *testing.T, conversationID, senderID int, body *string, replyTo *int) int {
	t.Helper()

	var id int
	err := dbPool.QueryRow(context.Background(),
		`INSERT INTO messages (conversation_id, sender_id, body, reply_to_id)
		 VALUES ($1, $2, $3, $4) RETURNING id`,
		conversationID, senderID, body, replyTo,
	).Scan(&id)
	if err != nil {
		t.Fatalf("create message: %v", err)
	}

	return id
}

// createMessages inserts n messages from senderID and returns their ids in order.
func createMessages(t *testing.T, conversationID, senderID, n int) []int {
	t.Helper()

	ids := make([]int, n)
	for i := range n {
		ids[i] = createMessage(t, conversationID, senderID, fmt.Sprintf("message %d", i+1))
	}
	return ids
}

func setMessageCreatedAt(t *testing.T, messageID int, at time.Time) {
	t.Helper()
	execSQL(t, `UPDATE messages SET created_at = $1 WHERE id = $2`, at, messageID)
}

// softDeleteMessage deletes a message for everyone, as DELETE /messages/:id does.
func softDeleteMessage(t *testing.T, messageID int) {
	t.Helper()
	execSQL(t, `UPDATE messages SET deleted_at = NOW(), body = NULL WHERE id = $1`, messageID)
	execSQL(t, `DELETE FROM message_attachments WHERE message_id = $1`, messageID)
}

// createObject inserts an object row owned by userID and returns its id.
// No file is uploaded to MinIO; use uploadToMinio for tests that read it.
func createObject(t *testing.T, userID int, purpose, status, contentType string) int {
	t.Helper()
	id, _ := createObjectWithKey(t, userID, purpose, status, contentType, 1024)
	return id
}

// createObjectWithKey is createObject with a chosen size, also returning the key.
func createObjectWithKey(t *testing.T, userID int, purpose, status, contentType string, size int64) (int, string) {
	t.Helper()

	key := uuid.NewString()

	var id int
	err := dbPool.QueryRow(context.Background(),
		`INSERT INTO objects (user_id, object_key, filename, declared_type, declared_size, status, purpose)
		 VALUES ($1, $2, 'file', $3, $4, $5, $6) RETURNING id`,
		userID, key, contentType, size, status, purpose,
	).Scan(&id)
	if err != nil {
		t.Fatalf("create object: %v", err)
	}

	return id, key
}

func attachObject(t *testing.T, messageID, objectID int) {
	t.Helper()
	execSQL(t, `INSERT INTO message_attachments (message_id, object_id) VALUES ($1, $2)`,
		messageID, objectID)
}

// insertRefreshToken stores a refresh token for userID and returns the raw
// token to send as the refresh_token cookie. The server only stores and
// compares the token's hash, so any string works.
func insertRefreshToken(t *testing.T, userID int, expiresAt time.Time, rotatedAt *time.Time) string {
	t.Helper()

	token := "test-refresh-" + uuid.NewString()
	execSQL(t, `INSERT INTO refresh_tokens (user_id, token_hash, expires_at, rotated_at)
		VALUES ($1, $2, $3, $4)`, userID, hashToken(token), expiresAt, rotatedAt)

	return token
}

// hashToken matches how the server hashes refresh tokens.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func execSQL(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := dbPool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

// =====================================================================
// Auth
// =====================================================================

// authCookie signs an access token for userID the same way the server does,
// so tests don't need to register and log in.
func authCookie(t *testing.T, userID int) *http.Cookie {
	t.Helper()
	return signedCookie(t, userID, time.Now(), cfg.AccessTokenDuration)
}

// expiredAuthCookie returns a correctly signed token that has already expired.
func expiredAuthCookie(t *testing.T, userID int) *http.Cookie {
	t.Helper()
	return signedCookie(t, userID, time.Now().Add(-time.Hour), time.Minute)
}

func signedCookie(t *testing.T, userID int, issuedAt time.Time, lifetime time.Duration) *http.Cookie {
	t.Helper()

	claims := jwt.MapClaims{
		"sub": userID,
		"iat": issuedAt.Unix(),
		"exp": issuedAt.Add(lifetime).Unix(),
		"jti": uuid.NewString(),
	}

	token, err := jwt.NewWithClaims(&jwt.SigningMethodEd25519{}, claims).SignedString(cfg.JWTPrivateKey)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	return &http.Cookie{Name: "access_token", Value: token}
}

// tokenSubject verifies an access token with the server's public key and
// returns its user id.
func tokenSubject(t *testing.T, token string) int {
	t.Helper()

	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) {
		return cfg.JWTPublicKey, nil
	}, jwt.WithValidMethods([]string{"EdDSA"}))
	if err != nil {
		t.Fatalf("access token doesn't verify: %v", err)
	}

	sub, ok := claims["sub"].(float64)
	if !ok {
		t.Fatalf("access token has no numeric sub claim: %v", claims)
	}
	return int(sub)
}

// =====================================================================
// Requests
// =====================================================================

type testResponse struct {
	Status  int
	Body    []byte
	Header  http.Header
	Cookies []*http.Cookie
}

// doRequest sends a request to the app. body can be nil, a string (sent as
// raw JSON, useful for malformed bodies) or any value to encode as JSON.
// nil cookies are skipped, so callers can pass an optional cookie directly.
func doRequest(t *testing.T, app *fiber.App, method, path string, body any, cookies ...*http.Cookie) testResponse {
	t.Helper()

	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		encoded, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("encode request body: %v", err)
		}
		reader = strings.NewReader(string(encoded))
	}

	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}

	resp, err := app.Test(req, testCfg)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	return testResponse{
		Status:  resp.StatusCode,
		Body:    data,
		Header:  resp.Header,
		Cookies: resp.Cookies(),
	}
}

// expectStatus fails the test if the status doesn't match, showing the body.
func expectStatus(t *testing.T, resp testResponse, want int) {
	t.Helper()

	if resp.Status != want {
		t.Fatalf("status = %d, want %d; body: %s", resp.Status, want, resp.Body)
	}
}

// expectError checks the status and that the body is a well-formed error
// response whose code matches the status.
func expectError(t *testing.T, resp testResponse, want int) response.ErrorDetail {
	t.Helper()

	expectStatus(t, resp, want)

	var errResp response.ErrorResponse
	if err := json.Unmarshal(resp.Body, &errResp); err != nil {
		t.Fatalf("decode error response: %v; body: %s", err, resp.Body)
	}
	if errResp.Error.Message == "" {
		t.Errorf("error response has no message; body: %s", resp.Body)
	}
	// Handlers that fail before reaching the service don't set a code,
	// so only check it when present.
	if errResp.Error.Code != 0 && errResp.Error.Code != want {
		t.Errorf("error code = %d, want %d", errResp.Error.Code, want)
	}

	return errResp.Error
}

// expectNoContent checks for a 204 with an empty body.
func expectNoContent(t *testing.T, resp testResponse) {
	t.Helper()

	expectStatus(t, resp, http.StatusNoContent)
	if len(resp.Body) != 0 {
		t.Errorf("204 response has a body: %s", resp.Body)
	}
}

// decodeData checks the status and decodes the {"data": ...} envelope.
func decodeData[T any](t *testing.T, resp testResponse, wantStatus int) T {
	t.Helper()

	expectStatus(t, resp, wantStatus)

	var envelope response.Response[T]
	if err := json.Unmarshal(resp.Body, &envelope); err != nil {
		t.Fatalf("decode response: %v; body: %s", err, resp.Body)
	}
	return envelope.Data
}

// rawData returns the raw JSON of the "data" field, to check for things
// like [] versus null.
func rawData(t *testing.T, resp testResponse) string {
	t.Helper()

	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &envelope); err != nil {
		t.Fatalf("decode response: %v; body: %s", err, resp.Body)
	}
	return string(envelope.Data)
}

func findCookie(resp testResponse, name string) *http.Cookie {
	for _, c := range resp.Cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// =====================================================================
// Database checks: all raw SQL used by assertions lives here.
// =====================================================================

type userRow struct {
	ID         int        `db:"id"`
	Username   string     `db:"username"`
	Password   string     `db:"password"`
	AvatarID   *int       `db:"avatar_id"`
	LastSeenAt *time.Time `db:"last_seen_at"`
	DeletedAt  *time.Time `db:"deleted_at"`
}

func getUserRow(t *testing.T, id int) userRow {
	t.Helper()

	var row userRow
	err := pgxscan.Get(context.Background(), dbPool, &row,
		`SELECT id, username, password, avatar_id, last_seen_at, deleted_at FROM users WHERE id = $1`, id)
	if err != nil {
		t.Fatalf("get user %d: %v", id, err)
	}
	return row
}

type conversationRow struct {
	ID        int     `db:"id"`
	Type      string  `db:"type"`
	Name      *string `db:"name"`
	AvatarID  *int    `db:"avatar_id"`
	CreatedBy int     `db:"created_by"`
}

func getConversationRow(t *testing.T, id int) conversationRow {
	t.Helper()

	var row conversationRow
	err := pgxscan.Get(context.Background(), dbPool, &row,
		`SELECT id, type, name, avatar_id, created_by FROM conversations WHERE id = $1`, id)
	if err != nil {
		t.Fatalf("get conversation %d: %v", id, err)
	}
	return row
}

type memberRow struct {
	UserID          int        `db:"user_id"`
	DeletedAt       *time.Time `db:"deleted_at"`
	AfterCursor     *int       `db:"after_cursor"`
	LastMessageRead *int       `db:"last_message_read"`
}

// getMemberRow returns the membership row, or nil if the user isn't a member.
func getMemberRow(t *testing.T, conversationID, userID int) *memberRow {
	t.Helper()

	var rows []memberRow
	err := pgxscan.Select(context.Background(), dbPool, &rows,
		`SELECT user_id, deleted_at, after_cursor, last_message_read FROM conversation_members
		 WHERE conversation_id = $1 AND user_id = $2`, conversationID, userID)
	if err != nil {
		t.Fatalf("get member %d of conversation %d: %v", userID, conversationID, err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// memberIDs returns a conversation's member ids, sorted.
func memberIDs(t *testing.T, conversationID int) []int {
	t.Helper()

	var ids []int
	err := pgxscan.Select(context.Background(), dbPool, &ids,
		`SELECT user_id FROM conversation_members WHERE conversation_id = $1 ORDER BY user_id`,
		conversationID)
	if err != nil {
		t.Fatalf("get members of conversation %d: %v", conversationID, err)
	}
	return ids
}

type messageRow struct {
	ID             int        `db:"id"`
	ConversationID int        `db:"conversation_id"`
	SenderID       int        `db:"sender_id"`
	ReplyToID      *int       `db:"reply_to_id"`
	Body           *string    `db:"body"`
	DeletedAt      *time.Time `db:"deleted_at"`
	EditedAt       *time.Time `db:"edited_at"`
}

func getMessageRow(t *testing.T, id int) messageRow {
	t.Helper()

	var row messageRow
	err := pgxscan.Get(context.Background(), dbPool, &row,
		`SELECT id, conversation_id, sender_id, reply_to_id, body, deleted_at, edited_at
		 FROM messages WHERE id = $1`, id)
	if err != nil {
		t.Fatalf("get message %d: %v", id, err)
	}
	return row
}

// attachmentObjectIDs returns the object ids attached to a message, sorted.
func attachmentObjectIDs(t *testing.T, messageID int) []int {
	t.Helper()

	var ids []int
	err := pgxscan.Select(context.Background(), dbPool, &ids,
		`SELECT object_id FROM message_attachments WHERE message_id = $1 ORDER BY object_id`, messageID)
	if err != nil {
		t.Fatalf("get attachments of message %d: %v", messageID, err)
	}
	return ids
}

type objectRow struct {
	ID           int    `db:"id"`
	UserID       int    `db:"user_id"`
	Key          string `db:"object_key"`
	Filename     string `db:"filename"`
	DeclaredType string `db:"declared_type"`
	DeclaredSize int64  `db:"declared_size"`
	Status       string `db:"status"`
	Purpose      string `db:"purpose"`
}

func getObjectRow(t *testing.T, id int) objectRow {
	t.Helper()

	var row objectRow
	err := pgxscan.Get(context.Background(), dbPool, &row,
		`SELECT id, user_id, object_key, filename, declared_type, declared_size, status, purpose
		 FROM objects WHERE id = $1`, id)
	if err != nil {
		t.Fatalf("get object %d: %v", id, err)
	}
	return row
}

func objectStatus(t *testing.T, id int) string {
	t.Helper()
	return getObjectRow(t, id).Status
}

type refreshTokenRow struct {
	ID        int        `db:"id"`
	UserID    int        `db:"user_id"`
	TokenHash string     `db:"token_hash"`
	ExpiresAt time.Time  `db:"expires_at"`
	RotatedAt *time.Time `db:"rotated_at"`
}

func refreshTokenRows(t *testing.T, userID int) []refreshTokenRow {
	t.Helper()

	var rows []refreshTokenRow
	err := pgxscan.Select(context.Background(), dbPool, &rows,
		`SELECT id, user_id, token_hash, expires_at, rotated_at FROM refresh_tokens
		 WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		t.Fatalf("get refresh tokens of user %d: %v", userID, err)
	}
	return rows
}

// countRows counts rows in a table. table is always a constant from the
// test itself, never user input.
func countRows(t *testing.T, table string) int {
	t.Helper()

	var n int
	err := dbPool.QueryRow(context.Background(), fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)).Scan(&n)
	if err != nil {
		t.Fatalf("count rows in %s: %v", table, err)
	}
	return n
}

// tableCounts snapshots the row count of every table, so a test can check
// that a request didn't insert or delete anything it shouldn't have.
func tableCounts(t *testing.T) map[string]int {
	t.Helper()

	counts := map[string]int{}
	for _, table := range []string{
		"users", "conversations", "conversation_members",
		"messages", "message_attachments", "objects", "refresh_tokens",
	} {
		counts[table] = countRows(t, table)
	}
	return counts
}

func expectTableCountsUnchanged(t *testing.T, before map[string]int) {
	t.Helper()

	after := tableCounts(t)
	for table, n := range before {
		if after[table] != n {
			t.Errorf("%s row count changed: %d -> %d", table, n, after[table])
		}
	}
}

// expectCountChange checks how much each listed table grew or shrank;
// tables not listed must not change.
func expectCountChange(t *testing.T, before map[string]int, delta map[string]int) {
	t.Helper()

	after := tableCounts(t)
	for table, n := range before {
		want := n + delta[table]
		if after[table] != want {
			t.Errorf("%s row count = %d, want %d (was %d)", table, after[table], want, n)
		}
	}
}

// =====================================================================
// Small utilities
// =====================================================================

func ptr[T any](v T) *T { return &v }

func derefOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}

func intOrNil(p *int) string {
	if p == nil {
		return "<nil>"
	}
	return fmt.Sprint(*p)
}

func expectIntPtr(t *testing.T, field string, got *int, want *int) {
	t.Helper()
	if intOrNil(got) != intOrNil(want) {
		t.Errorf("%s = %s, want %s", field, intOrNil(got), intOrNil(want))
	}
}

func expectInts(t *testing.T, field string, got, want []int) {
	t.Helper()
	if got == nil {
		got = []int{}
	}
	if want == nil {
		want = []int{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", field, got, want)
	}
}

func sorted(ids []int) []int {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

// expectAttachments compares attachments by every field, ignoring order.
func expectAttachments(t *testing.T, field string, got, want []response.Attachment) {
	t.Helper()
	byID := func(a, b response.Attachment) int { return a.ObjectID - b.ObjectID }
	got = slices.SortedFunc(slices.Values(got), byID)
	want = slices.SortedFunc(slices.Values(want), byID)
	if !slices.Equal(got, want) {
		t.Errorf("%s = %+v, want %+v", field, got, want)
	}
}

// within checks a time is close to an expected time.
func within(t *testing.T, field string, got, want time.Time, tolerance time.Duration) {
	t.Helper()
	diff := got.Sub(want)
	if diff < -tolerance || diff > tolerance {
		t.Errorf("%s = %v, want within %v of %v", field, got, tolerance, want)
	}
}
