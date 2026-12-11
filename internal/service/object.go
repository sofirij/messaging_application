package service

import (
	"app/internal/model/request"
	"app/internal/model/response"
	"app/internal/repository"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"log"

	"github.com/gabriel-vasile/mimetype"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"
)

// purpose
const avatar = "avatar"
const attachment = "attachment"

// status
const verified = "verified"
const pending = "pending"
const attached = "attached"
const rejected = "rejected"
const deleted = "deleted"
const unattached = "unattached"

// allowed avatarTypes
var allowedAvatarTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
}

const uploadLimit = 100 * 1024 * 1024 //100MB

const presignedGetExpiryTime = 60 * time.Minute
const presignedPostExpiryTime = 5 * time.Minute

type objectService struct {
	objectRepo       repository.ObjectRepository
	messageRepo      repository.MessageRepository
	conversationRepo repository.ConversationRepository
	mc               *minio.Client
}

type ObjectService interface {
	Get(ctx context.Context, userID, objectID int) (*string, error)
	Upload(ctx context.Context, userID int, req request.Upload) (*response.ObjectUploadResponse, error)
	Verify(ctx context.Context, userID, objectID int) error
}

func NewObjectService(objectRepo repository.ObjectRepository, messageRepo repository.MessageRepository, conversationRepo repository.ConversationRepository, mc *minio.Client) ObjectService {
	return &objectService{
		objectRepo:       objectRepo,
		messageRepo:      messageRepo,
		conversationRepo: conversationRepo,
		mc:               mc,
	}
}

func (o *objectService) Verify(ctx context.Context, userID, objectID int) error {
	const maxDetectRange = 1024 * 1024 // 1MB
	mimetype.SetLimit(maxDetectRange)

	// user must own the object
	object, err := o.objectRepo.GetByID(ctx, objectID)
	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		return &Error{
			Message: "object not found",
			Code:    ErrCodeNotFound,
		}
	}

	if err != nil {
		return err
	}

	if object.UserID != userID {
		return &Error{
			Message: "user doesn't own this object",
			Code:    ErrCodeForbidden,
		}
	}

	// can only verify a pending object
	if object.Status != pending {
		return &Error{
			Message: "can only verify a pending object",
			Code:    ErrCodeBadRequest,
		}
	}

	// detect content type using only a few bytes
	opts := minio.GetObjectOptions{}
	opts.SetRange(0, maxDetectRange-1)

	objRange, err := o.mc.GetObject(ctx, pending, object.Purpose+"/"+object.Key, opts)

	if err != nil {
		return err
	}
	defer objRange.Close()

	buffer, err := io.ReadAll(io.LimitReader(objRange, maxDetectRange))
	if err != nil {
		resp := minio.ToErrorResponse(err)
		if resp.Code == minio.NoSuchKey {
			return &Error{
				Message: "object not uploaded",
				Code:    ErrCodeBadRequest,
			}
		}
		return err
	}

	mime := mimetype.Detect(buffer)

	// verify the content type and size match the object
	// if unverified set object as rejected
	stat, err := o.mc.StatObject(ctx, pending, object.Purpose+"/"+object.Key, minio.StatObjectOptions{})
	if err != nil {
		return err
	}

	if !mime.Is(object.DeclaredType) || stat.Size != object.DeclaredSize {
		_, err := o.objectRepo.SetObjectStatus(ctx, object.ID, rejected)
		if err != nil {
			return err
		}

		log.Printf("Minio: Size=%d Type=%s\n", stat.Size, mime.String())
		log.Printf("Declared: Size=%d Type=%s\n", object.DeclaredSize, object.DeclaredType)

		return &Error{
			Message: "uploaded object doesn't match expected object",
			Code:    ErrCodeBadRequest,
		}
	}

	_, err = o.objectRepo.SetObjectStatus(ctx, object.ID, verified)
	if err != nil {
		return err
	}

	return nil
}

// returns presigned url needed by the client to store the object
func (o *objectService) Upload(ctx context.Context, userID int, req request.Upload) (*response.ObjectUploadResponse, error) {
	// verify object is of the right purpose
	if req.Purpose != avatar && req.Purpose != attachment {
		return nil, &Error{
			Message: "invalid purpose",
			Code:    ErrCodeBadRequest,
		}
	}

	// verify filename
	if err := verifyFilename(req.Filename); err != nil {
		return nil, err
	}

	// verify file type
	mime := mimetype.Lookup(req.DeclaredType)
	if mime == nil {
		return nil, &Error{
			Message: "invalid file type",
			Code:    ErrCodeBadRequest,
		}
	}

	// verify file type and size are within purpose constraints
	if req.DeclaredSize > uploadLimit {
		return nil, &Error{
			Message: "upload limit is 100MB",
			Code:    ErrCodeBadRequest,
		}
	}

	if req.DeclaredSize <= 0 {
		return nil, &Error{
			Message: "declared size should be positive",
			Code:    ErrCodeBadRequest,
		}
	}

	if req.Purpose == avatar && !allowedAvatarTypes[req.DeclaredType] {
		return nil, &Error{
			Message: "avatar object should be a png or jpeg",
			Code:    ErrCodeBadRequest,
		}
	}

	key := uuid.New()

	object, err := o.objectRepo.AddWithStatusPending(ctx, userID, key.String(), req.Filename, req.DeclaredType, req.DeclaredSize, req.Purpose)
	if err != nil {
		return nil, err
	}

	objectKey := object.Purpose + "/" + object.Key

	policy := minio.NewPostPolicy()

	policy.SetBucket(pending)
	policy.SetKey(objectKey)
	policy.SetExpires(time.Now().Add(presignedPostExpiryTime))
	policy.SetContentType(req.DeclaredType)
	policy.SetContentLengthRange(req.DeclaredSize, req.DeclaredSize)

	resource, formData, err := o.mc.PresignedPostPolicy(ctx, policy)
	if err != nil {
		return nil, err
	}

	presignedURL := resource.String()

	return &response.ObjectUploadResponse{
		ObjectID:     object.ID,
		PresignedURL: presignedURL,
		FormData:     formData,
	}, nil
}

func (o *objectService) Get(ctx context.Context, userID int, objectID int) (*string, error) {
	object, err := o.objectRepo.GetByID(ctx, objectID)
	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		return nil, &Error{
			Message: "object not found",
			Code:    ErrCodeNotFound,
		}
	}

	if err != nil {
		return nil, err
	}

	if object.Status != verified && object.Status != attached {
		return nil, &Error{
			Message: "object is not verified",
			Code:    ErrCodeForbidden,
		}
	}

	objectKey := object.Purpose + "/" + object.Key

	var bucket string
	if object.Status == verified || object.Status == pending {
		bucket = pending
	} else {
		bucket = attached
	}

	if object.Purpose == avatar {
		presignedURL, err := genPresignedGetURL(ctx, o.mc, bucket, objectKey, object.Filename, object.DeclaredType)
		if err != nil {
			return nil, err
		}

		return presignedURL, nil
	} else {
		// attachment hasn't been sent yet
		media, err := o.messageRepo.GetAttachmentByObjectID(ctx, objectID)
		if err != nil && errors.Is(err, pgx.ErrNoRows) {
			return nil, &Error{
				Message: "object not found",
				Code:    ErrCodeNotFound,
			}
		}

		if err != nil {
			return nil, err
		}

		// message hasn't been sent in conversation yet
		message, err := o.messageRepo.GetByID(ctx, media.MessageID)
		if err != nil && errors.Is(err, pgx.ErrNoRows) {
			return nil, &Error{
				Message: "object not found",
				Code:    ErrCodeNotFound,
			}
		}

		if err != nil {
			return nil, err
		}

		if message.DeletedAt != nil {
			return nil, &Error{
				Message: "access forbidden",
				Code:    ErrCodeForbidden,
			}
		}

		_, err = o.conversationRepo.GetMember(ctx, message.ConversationID, userID)
		if err != nil && errors.Is(err, pgx.ErrNoRows) {
			return nil, &Error{
				Message: "access forbidden",
				Code:    ErrCodeForbidden,
			}
		}

		if err != nil {
			return nil, err
		}

		presignedURL, err := genPresignedGetURL(ctx, o.mc, bucket, objectKey, object.Filename, object.DeclaredType)
		if err != nil {
			return nil, err
		}

		return presignedURL, nil
	}
}

func genPresignedGetURL(ctx context.Context, mc *minio.Client, bucket string, key string, filename string, contentType string) (*string, error) {
	reqParams := make(url.Values)
	reqParams.Set("response-cache-control", fmt.Sprintf("private, max-age=%d, immutable", int64(presignedGetExpiryTime.Seconds())))

	var contentDisposition string
	prefixType, _, _ := strings.Cut(contentType, "/")
	if prefixType == "application" {
		contentDisposition = mime.FormatMediaType("attachment", map[string]string{"filename": filename})
		if contentDisposition == "" {
			contentDisposition = "attachment"
		}
	} else {
		contentDisposition = "inline"
	}
	reqParams.Set("response-content-disposition", contentDisposition)

	presignedURL, err := mc.PresignedGetObject(ctx, bucket, key, presignedGetExpiryTime, reqParams)
	if err != nil {
		return nil, err
	}

	redirectTo := presignedURL.String()

	return &redirectTo, nil
}

func verifyAvatarObject(ctx context.Context, objectRepo repository.ObjectRepository, userID int, avatarID int) error {
	object, err := objectRepo.GetByID(ctx, avatarID)
	if err != nil {
		return err
	}

	if object.UserID != userID {
		return &Error{
			Message: "access forbidden",
			Code:    ErrCodeForbidden,
		}
	}

	if object.Purpose != avatar {
		return &Error{
			Message: fmt.Sprintf(`object is not of %s purpose`, avatar),
			Code:    ErrCodeBadRequest,
		}
	}

	if object.Status != verified {
		return &Error{
			Message: "object isn't verified",
			Code:    ErrCodeBadRequest,
		}
	}

	return nil
}

func verifyAttachmentObject(ctx context.Context, objectRepo repository.ObjectRepository, userID int, avatarID int) error {
	object, err := objectRepo.GetByID(ctx, avatarID)
	if err != nil {
		return err
	}

	if object.UserID != userID {
		return &Error{
			Message: "access forbidden ",
			Code:    ErrCodeForbidden,
		}
	}

	if object.Status != "verified" {
		return &Error{
			Message: "object isn't verified",
			Code:    ErrCodeBadRequest,
		}
	}

	return nil
}

func verifyFilename(name string) error {
	toReject := `/\:*?<>|"`

	name = strings.TrimSpace(name)

	if name == "" {
		return &Error{
			Message: "empty filename",
			Code:    ErrCodeBadRequest,
		}
	}

	if name == "." || name == ".." {
		return &Error{
			Message: "invalid filename",
			Code:    ErrCodeBadRequest,
		}
	}

	if strings.ContainsAny(name, toReject) {
		return &Error{
			Message: fmt.Sprintf(`filename cannot contain "%s"`, toReject),
			Code:    ErrCodeBadRequest,
		}
	}

	if !utf8.ValidString(name) {
		return &Error{
			Message: "filename should be valid utf8 string",
			Code:    ErrCodeBadRequest,
		}
	}

	if len(name) > 255 {
		return &Error{
			Message: "filename length limit is 255",
			Code:    ErrCodeBadRequest,
		}
	}

	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return &Error{
				Message: "no control characters allowed in filename",
				Code:    ErrCodeBadRequest,
			}
		}
	}

	return nil
}
