package v2

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"app/internal/model/response"

	"github.com/minio/minio-go/v7"
)

// objectUploadPath is where clients request an upload. The route is
// currently registered as POST /objects/:id even though the handler never
// reads :id, so any value works here. If you change the route to
// POST /objects, change this constant.
const objectUploadPath = "/api/v1/objects/new"

func objectPath(id any) string       { return fmt.Sprintf("/api/v1/objects/%v", id) }
func verifyObjectPath(id any) string { return objectPath(id) + "/verify" }

// requireMinio skips tests that need a real MinIO server.
func requireMinio(t *testing.T) {
	t.Helper()
	if minioClient == nil {
		t.Skip("MinIO isn't configured in .env.test (MINIO_ENDPOINT, MINIO_ACCESS_KEY_ID, MINIO_SECRET_ACCESS_KEY, MINIO_USE_SSL)")
	}
}

// putFile uploads bytes straight into a bucket, the way a client's upload
// would end up, so verify and get can be tested on their own.
func putFile(t *testing.T, bucket, key string, data []byte, contentType string) {
	t.Helper()

	_, err := minioClient.PutObject(context.Background(), bucket, key, bytes.NewReader(data),
		int64(len(data)), minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		t.Fatalf("put %s/%s: %v", bucket, key, err)
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ---------------------------------------------------------------------
// POST /objects   (request an upload)
// ---------------------------------------------------------------------

func TestRequestUpload(t *testing.T) {
	t.Run("creates a pending object and returns a presigned URL", func(t *testing.T) {
		requireMinio(t)
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPost, objectUploadPath, map[string]any{
			"filename": "report.pdf", "declared_type": "application/pdf",
			"declared_size": 2048, "purpose": "attachment",
		}, authCookie(t, alice))

		got := decodeData[response.ObjectUploadResponse](t, resp, http.StatusOK)
		row := getObjectRow(t, got.ObjectID)
		want := objectRow{
			ID: got.ObjectID, UserID: alice, Key: row.Key, Filename: "report.pdf",
			DeclaredType: "application/pdf", DeclaredSize: 2048, Status: "pending", Purpose: "attachment",
		}
		if row != want {
			t.Errorf("row = %+v\nwant  %+v", row, want)
		}

		u, err := url.Parse(got.PresignedURL)
		if err != nil {
			t.Fatalf("presigned_url isn't a URL: %q", got.PresignedURL)
		}
		if u.Host != cfg.MinioEndpoint {
			t.Errorf("presigned_url host = %q, want the MinIO endpoint %q", u.Host, cfg.MinioEndpoint)
		}
		if !strings.Contains(u.Path, pendingBucket) {
			t.Errorf("presigned_url %q doesn't point at the %q bucket", got.PresignedURL, pendingBucket)
		}
	})

	t.Run("the response is enough for a client to upload the file", func(t *testing.T) {
		// A presigned POST needs the policy and signature form fields as well
		// as the URL. This expects them under data.form_data; rename the key
		// here if you choose a different name.
		requireMinio(t)
		app := setupApp(t)
		alice := createUser(t, "alice")
		file := pngBytes(t)

		resp := doRequest(t, app, http.MethodPost, objectUploadPath, map[string]any{
			"filename": "me.png", "declared_type": "image/png",
			"declared_size": len(file), "purpose": "avatar",
		}, authCookie(t, alice))
		expectStatus(t, resp, http.StatusOK)

		var body struct {
			Data struct {
				ObjectID     int               `json:"object_id"`
				PresignedURL string            `json:"presigned_url"`
				FormData     map[string]string `json:"form_data"`
			} `json:"data"`
		}
		if err := json.Unmarshal(resp.Body, &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Data.FormData) == 0 {
			t.Fatalf("response has no form_data, so a client can't sign the upload: %s", resp.Body)
		}

		status, msg := postToPresignedURL(t, body.Data.PresignedURL, body.Data.FormData, "me.png", file)
		if status < 200 || status > 299 {
			t.Fatalf("upload to MinIO failed: %d %s", status, msg)
		}

		row := getObjectRow(t, body.Data.ObjectID)
		if _, err := minioClient.StatObject(context.Background(), pendingBucket,
			row.Purpose+"/"+row.Key, minio.StatObjectOptions{}); err != nil {
			t.Errorf("uploaded file not found in the pending bucket: %v", err)
		}
	})

	t.Run("png and jpeg avatars are accepted", func(t *testing.T) {
		requireMinio(t)
		app := setupApp(t)
		alice := createUser(t, "alice")

		for _, typ := range []string{"image/png", "image/jpeg"} {
			resp := doRequest(t, app, http.MethodPost, objectUploadPath, map[string]any{
				"filename": "me", "declared_type": typ, "declared_size": 1000, "purpose": "avatar",
			}, authCookie(t, alice))
			expectStatus(t, resp, http.StatusOK)
		}
	})

	t.Run("exactly 100MB is accepted", func(t *testing.T) {
		requireMinio(t)
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPost, objectUploadPath, map[string]any{
			"filename": "big.mp4", "declared_type": "video/mp4",
			"declared_size": 100 * 1024 * 1024, "purpose": "attachment",
		}, authCookie(t, alice))

		expectStatus(t, resp, http.StatusOK)
	})

	// None of these reach MinIO, so they run without it.
	invalid := []struct {
		name string
		body any
	}{
		{"invalid purpose", map[string]any{"filename": "a.png", "declared_type": "image/png", "declared_size": 10, "purpose": "banner"}},
		{"unknown content type", map[string]any{"filename": "a.xyz", "declared_type": "foo/bar", "declared_size": 10, "purpose": "attachment"}},
		{"empty content type", map[string]any{"filename": "a", "declared_type": "", "declared_size": 10, "purpose": "attachment"}},
		{"gif avatar", map[string]any{"filename": "a.gif", "declared_type": "image/gif", "declared_size": 10, "purpose": "avatar"}},
		{"pdf avatar", map[string]any{"filename": "a.pdf", "declared_type": "application/pdf", "declared_size": 10, "purpose": "avatar"}},
		{"svg avatar", map[string]any{"filename": "a.svg", "declared_type": "image/svg+xml", "declared_size": 10, "purpose": "avatar"}},
		{"over 100MB", map[string]any{"filename": "a.mp4", "declared_type": "video/mp4", "declared_size": 100*1024*1024 + 1, "purpose": "attachment"}},
		{"zero size", map[string]any{"filename": "a.png", "declared_type": "image/png", "declared_size": 0, "purpose": "attachment"}},
		{"negative size", map[string]any{"filename": "a.png", "declared_type": "image/png", "declared_size": -1, "purpose": "attachment"}},
		{"empty filename", map[string]any{"filename": "", "declared_type": "image/png", "declared_size": 10, "purpose": "attachment"}},
		{"malformed JSON", `{"filename":`},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			before := tableCounts(t)

			resp := doRequest(t, app, http.MethodPost, objectUploadPath, tt.body, authCookie(t, alice))

			expectError(t, resp, http.StatusBadRequest)
			expectTableCountsUnchanged(t, before)
		})
	}
}

// postToPresignedURL uploads a file the way a browser would, with a
// multipart form containing the policy fields followed by the file.
func postToPresignedURL(t *testing.T, target string, fields map[string]string, filename string, data []byte) (int, string) {
	t.Helper()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	part.Write(data)
	w.Close()

	resp, err := http.Post(target, w.FormDataContentType(), &buf)
	if err != nil {
		t.Fatalf("post to presigned URL: %v", err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(msg)
}

// ---------------------------------------------------------------------
// POST /objects/:id/verify
// ---------------------------------------------------------------------

func TestVerifyObject(t *testing.T) {
	type upload struct {
		data        []byte
		contentType string // what the client sent when uploading
	}

	cases := []struct {
		name         string
		declaredType string
		declaredSize func(file []byte) int64
		upload       func(t *testing.T) *upload // nil: nothing uploaded
		wantStatus   int
		wantObject   string
	}{
		{
			name:         "matching upload is verified",
			declaredType: "image/png",
			upload:       func(t *testing.T) *upload { return &upload{pngBytes(t), "image/png"} },
			wantStatus:   http.StatusNoContent,
			wantObject:   "verified",
		},
		{
			name:         "uploaded with a different content type",
			declaredType: "image/png",
			upload:       func(t *testing.T) *upload { return &upload{jpegBytes(t), "image/jpeg"} },
			wantStatus:   http.StatusBadRequest,
			wantObject:   "rejected",
		},
		{
			// The upload's Content-Type is chosen by the client, so it proves
			// nothing; the bytes themselves must be checked.
			name:         "content isn't really the declared type",
			declaredType: "image/png",
			upload: func(*testing.T) *upload {
				return &upload{[]byte("<html><script>alert(1)</script></html>"), "image/png"}
			},
			wantStatus: http.StatusBadRequest,
			wantObject: "rejected",
		},
		{
			name:         "size differs from the declared size",
			declaredType: "image/png",
			declaredSize: func(file []byte) int64 { return int64(len(file)) + 1 },
			upload:       func(t *testing.T) *upload { return &upload{pngBytes(t), "image/png"} },
			wantStatus:   http.StatusBadRequest,
			wantObject:   "rejected",
		},
		{
			// The client may still be uploading, so this shouldn't reject.
			name:         "nothing uploaded yet",
			declaredType: "image/png",
			upload:       nil,
			wantStatus:   http.StatusBadRequest,
			wantObject:   "pending",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			requireMinio(t)
			app := setupApp(t)
			alice := createUser(t, "alice")

			var file []byte
			var up *upload
			if tt.upload != nil {
				up = tt.upload(t)
				file = up.data
			}
			size := int64(len(pngBytes(t)))
			if file != nil {
				size = int64(len(file))
			}
			if tt.declaredSize != nil {
				size = tt.declaredSize(file)
			}
			id, key := createObjectWithKey(t, alice, "avatar", "pending", tt.declaredType, size)
			if up != nil {
				putFile(t, pendingBucket, "avatar/"+key, up.data, up.contentType)
			}

			resp := doRequest(t, app, http.MethodPost, verifyObjectPath(id), nil, authCookie(t, alice))

			if tt.wantStatus == http.StatusNoContent {
				expectNoContent(t, resp)
			} else {
				expectError(t, resp, tt.wantStatus)
			}
			if s := objectStatus(t, id); s != tt.wantObject {
				t.Errorf("status = %q, want %q", s, tt.wantObject)
			}
		})
	}

	// These fail before MinIO is involved.
	t.Run("someone else's object", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		id := createObject(t, alice, "avatar", "pending", "image/png")

		resp := doRequest(t, app, http.MethodPost, verifyObjectPath(id), nil, authCookie(t, bob))

		expectError(t, resp, http.StatusForbidden)
		if s := objectStatus(t, id); s != "pending" {
			t.Errorf("status = %q, want pending", s)
		}
	})

	for _, status := range []string{"verified", "rejected", "attached", "deleted"} {
		t.Run("already "+status, func(t *testing.T) {
			app := setupApp(t)
			alice := createUser(t, "alice")
			id := createObject(t, alice, "avatar", status, "image/png")

			resp := doRequest(t, app, http.MethodPost, verifyObjectPath(id), nil, authCookie(t, alice))

			expectError(t, resp, http.StatusBadRequest)
			if s := objectStatus(t, id); s != status {
				t.Errorf("status changed to %q", s)
			}
		})
	}

	t.Run("object that doesn't exist", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPost, verifyObjectPath(999999), nil, authCookie(t, alice))

		expectError(t, resp, http.StatusNotFound)
	})

	t.Run("non-numeric id", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodPost, verifyObjectPath("abc"), nil, authCookie(t, alice))

		expectError(t, resp, http.StatusBadRequest)
	})
}

// ---------------------------------------------------------------------
// GET /objects/:id   (redirects to a presigned MinIO URL)
// ---------------------------------------------------------------------

func TestGetObject(t *testing.T) {
	// expectRedirectToFile checks the redirect points at the right bucket and
	// key in MinIO, then follows it and checks the bytes.
	expectRedirectToFile := func(t *testing.T, resp testResponse, bucket, key string, want []byte) {
		t.Helper()

		expectStatus(t, resp, http.StatusFound)
		location := resp.Header.Get("Location")
		u, err := url.Parse(location)
		if err != nil || u.Host != cfg.MinioEndpoint {
			t.Fatalf("Location = %q, want a URL on %s", location, cfg.MinioEndpoint)
		}
		if wantPath := "/" + bucket + "/" + key; u.Path != wantPath {
			t.Errorf("Location path = %q, want %q", u.Path, wantPath)
		}

		got, err := http.Get(location)
		if err != nil {
			t.Fatalf("follow redirect: %v", err)
		}
		defer got.Body.Close()
		data, _ := io.ReadAll(got.Body)
		if got.StatusCode != http.StatusOK {
			t.Fatalf("presigned URL returned %d: %s", got.StatusCode, data)
		}
		if !bytes.Equal(data, want) {
			t.Error("presigned URL served different bytes")
		}
	}

	t.Run("any logged-in user can view a verified avatar", func(t *testing.T) {
		requireMinio(t)
		app := setupApp(t)
		alice := createUser(t, "alice")
		stranger := createUser(t, "stranger")
		file := pngBytes(t)
		id, key := createObjectWithKey(t, alice, "avatar", "verified", "image/png", int64(len(file)))
		putFile(t, pendingBucket, "avatar/"+key, file, "image/png")

		resp := doRequest(t, app, http.MethodGet, objectPath(id), nil, authCookie(t, stranger))

		expectRedirectToFile(t, resp, pendingBucket, "avatar/"+key, file)
	})

	t.Run("attached avatars are served from the attached bucket", func(t *testing.T) {
		requireMinio(t)
		app := setupApp(t)
		alice := createUser(t, "alice")
		file := pngBytes(t)
		id, key := createObjectWithKey(t, alice, "avatar", "attached", "image/png", int64(len(file)))
		putFile(t, attachedBucket, "avatar/"+key, file, "image/png")

		resp := doRequest(t, app, http.MethodGet, objectPath(id), nil, authCookie(t, alice))

		expectRedirectToFile(t, resp, attachedBucket, "avatar/"+key, file)
	})

	t.Run("conversation members can view an attachment", func(t *testing.T) {
		requireMinio(t)
		app := setupApp(t)
		alice := createUser(t, "alice")
		bob := createUser(t, "bob")
		conv := createConversation(t, "direct", nil, alice, bob)
		msg := createMessage(t, conv, alice, "photo")
		file := pngBytes(t)
		id, key := createObjectWithKey(t, alice, "attachment", "attached", "image/png", int64(len(file)))
		putFile(t, attachedBucket, "attachment/"+key, file, "image/png")
		attachObject(t, msg, id)

		resp := doRequest(t, app, http.MethodGet, objectPath(id), nil, authCookie(t, bob))

		expectRedirectToFile(t, resp, attachedBucket, "attachment/"+key, file)
	})

	denied := []struct {
		name  string
		setup func(t *testing.T, f objectFixture) (objectID int, as int)
		want  int
	}{
		{"non-member viewing an attachment", func(t *testing.T, f objectFixture) (int, int) {
			return f.sentAttachment, f.carol
		}, http.StatusForbidden},
		{"another user's attachment that hasn't been sent", func(t *testing.T, f objectFixture) (int, int) {
			return createObject(t, f.alice, "attachment", "verified", "image/png"), f.bob
		}, http.StatusForbidden},
		{"attachment of a deleted message", func(t *testing.T, f objectFixture) (int, int) {
			softDeleteMessage(t, f.message)
			return f.sentAttachment, f.bob
		}, http.StatusNotFound},
		{"pending object", func(t *testing.T, f objectFixture) (int, int) {
			return createObject(t, f.alice, "avatar", "pending", "image/png"), f.alice
		}, http.StatusForbidden},
		{"rejected object", func(t *testing.T, f objectFixture) (int, int) {
			return createObject(t, f.alice, "avatar", "rejected", "image/png"), f.alice
		}, http.StatusForbidden},
		{"deleted object", func(t *testing.T, f objectFixture) (int, int) {
			return createObject(t, f.alice, "avatar", "deleted", "image/png"), f.alice
		}, http.StatusForbidden},
		{"object that doesn't exist", func(t *testing.T, f objectFixture) (int, int) {
			return 999999, f.alice
		}, http.StatusNotFound},
	}
	for _, tt := range denied {
		t.Run(tt.name, func(t *testing.T) {
			app := setupApp(t)
			f := newObjectFixture(t)
			id, as := tt.setup(t, f)

			resp := doRequest(t, app, http.MethodGet, objectPath(id), nil, authCookie(t, as))

			expectError(t, resp, tt.want)
			if loc := resp.Header.Get("Location"); loc != "" {
				t.Errorf("denied request still redirected to %q", loc)
			}
		})
	}

	t.Run("non-numeric id", func(t *testing.T) {
		app := setupApp(t)
		alice := createUser(t, "alice")

		resp := doRequest(t, app, http.MethodGet, objectPath("abc"), nil, authCookie(t, alice))

		expectError(t, resp, http.StatusBadRequest)
	})
}

type objectFixture struct {
	alice, bob, carol int // carol isn't in the conversation
	message           int
	sentAttachment    int // attached to message, in alice and bob's conversation
}

func newObjectFixture(t *testing.T) objectFixture {
	t.Helper()

	var f objectFixture
	f.alice = createUser(t, "alice")
	f.bob = createUser(t, "bob")
	f.carol = createUser(t, "carol")
	conv := createConversation(t, "direct", nil, f.alice, f.bob)
	f.message = createMessage(t, conv, f.alice, "photo")
	f.sentAttachment = createObject(t, f.alice, "attachment", "attached", "image/png")
	attachObject(t, f.message, f.sentAttachment)
	return f
}
