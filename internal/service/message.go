package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/model/db"
	"app/internal/model/request"
	"app/internal/model/response"
	"app/internal/repository"

	"github.com/jackc/pgx/v5"
)

const (
	attachmentLimit   = 10
	messageLimit      = 20
	editMessageWindow = 15 * time.Minute
)

type MessageService interface {
	Create(ctx context.Context, senderID, conversationID int, req request.MessageCreateRequest) (*response.MessageResponse, error)
	UpdateBody(ctx context.Context, senderID, messageID int, req request.MessageEditRequest) error
	GetByConversationID(ctx context.Context, userID, conversationID int, before, at *int, limit int) (*response.PaginatedMessageResponse, error)
	SoftDelete(ctx context.Context, senderID, messageID int) (*response.MessageResponse, error)
	MarkAsRead(ctx context.Context, userID, conversationID, messageID int) error
	GetByID(ctx context.Context, userID, messageID int) (*response.MessageResponse, error)
}

type messageService struct {
	messageRepo      repository.MessageRepository
	conversationRepo repository.ConversationRepository
	objectRepo       repository.ObjectRepository
}

func NewMessageService(messageRepo repository.MessageRepository, conversationRepo repository.ConversationRepository, objectRepo repository.ObjectRepository) MessageService {
	return &messageService{
		messageRepo:      messageRepo,
		conversationRepo: conversationRepo,
		objectRepo:       objectRepo,
	}
}

func (m *messageService) Create(ctx context.Context, senderID, conversationID int, req request.MessageCreateRequest) (*response.MessageResponse, error) {
	// too many attachments
	if len(req.Attachments) > attachmentLimit {
		return nil, &Error{
			Code:    ErrCodeBadRequest,
			Message: fmt.Sprintf("more than %d attachments", attachmentLimit),
		}
	}

	// missing body and attachments
	if (req.Body == nil || strings.TrimSpace(*req.Body) == "") && (len(req.Attachments) == 0) {
		return nil, &Error{
			Code:    ErrCodeBadRequest,
			Message: "missing body",
		}
	}

	// verify user owns objects and its verified
	for _, attachment := range req.Attachments {
		err := verifyAttachmentObject(ctx, m.objectRepo, senderID, attachment)
		if err != nil {
			return nil, err
		}
	}

	err := userInConversation(ctx, m.conversationRepo, conversationID, senderID)

	if err != nil {
		return nil, err
	}

	// ensure replied message is in conversation
	if req.ReplyToID != nil {
		message, err := m.messageRepo.GetByID(ctx, *req.ReplyToID)

		if err != nil {
			return nil, err
		}

		if message.ConversationID != conversationID {
			return nil, &Error{
				Code:    ErrCodeBadRequest,
				Message: "replied message not in conversation",
			}
		}
	}

	message, _, err := m.messageRepo.CreateWithAttachments(ctx, conversationID, senderID, req.ReplyToID, req.Body, req.Attachments)

	if err != nil {
		return nil, err
	}

	resp, err := getMessageByID(ctx, m.messageRepo, m.objectRepo, message.ID)

	if err != nil {
		return nil, err
	}

	return resp, nil
}

func (m *messageService) UpdateBody(ctx context.Context, senderID int, messageID int, req request.MessageEditRequest) error {
	message, err := userOwnsMessage(ctx, m.messageRepo, messageID, senderID)

	if err != nil {
		return err
	}

	// message past edit window
	if time.Since(message.CreatedAt) > editMessageWindow {
		return &Error{
			Code:    ErrCodeForbidden,
			Message: "edit window has expired",
		}
	}

	// cannot edit deleted message
	if message.DeletedAt != nil {
		return &Error{
			Code:    ErrCodeNotFound,
			Message: "message not found",
		}
	}

	_, err = m.messageRepo.UpdateBody(ctx, messageID, req.Body)

	if err != nil {
		return err
	}

	return nil
}

func (m *messageService) SoftDelete(ctx context.Context, senderID, messageID int) (*response.MessageResponse, error) {
	message, err := userOwnsMessage(ctx, m.messageRepo, messageID, senderID)

	if err != nil {
		return nil, err
	}

	// cannot delete deleted message
	if message.DeletedAt != nil {
		return nil, &Error{
			Code:    ErrCodeNotFound,
			Message: "message not found",
		}
	}

	message, err = m.messageRepo.SoftDelete(ctx, messageID)

	if err != nil {
		return nil, err
	}

	resp, err := getMessageByID(ctx, m.messageRepo, m.objectRepo, message.ID)

	if err != nil {
		return nil, err
	}

	return resp, nil
}

/*
ensure user is in conversation, get messages, get message attachments, generate paginated response
*/
func (m *messageService) GetByConversationID(ctx context.Context, userID, conversationID int, before, at *int, limit int) (*response.PaginatedMessageResponse, error) {
	err := userInConversation(ctx, m.conversationRepo, conversationID, userID)

	if err != nil {
		return nil, err
	}

	if limit > messageLimit {
		limit = messageLimit
	}

	member, err := m.conversationRepo.GetMember(ctx, conversationID, userID)

	if err != nil {
		return nil, err
	}

	var messages []db.Message
	var previousCursor *int
	var nextCursor *int

	if at != nil {
		messages, previousCursor, nextCursor, err = m.messageRepo.GetAtIDByConversationID(ctx, conversationID, *at, member.AfterCursor, limit)

		if err != nil {
			return nil, err
		}
	} else {
		messages, previousCursor, nextCursor, err = m.messageRepo.GetBeforeIDByConversationID(ctx, conversationID, before, member.AfterCursor, limit)

		if err != nil {
			return nil, err
		}
	}

	messageIDs := make([]int, len(messages))
	for i, message := range messages {
		messageIDs[i] = message.ID
	}

	attachments, err := m.messageRepo.GetAttachmentsByMessageIDs(ctx, messageIDs)

	if err != nil {
		return nil, err
	}

	attachmentMap := make(map[int][]db.MessageAttachment)
	for _, a := range attachments {
		attachmentMap[a.MessageID] = append(attachmentMap[a.MessageID], a)
	}

	// get reply metadata for messages with replies
	replyIDs := make([]int, 0)
	for _, message := range messages {
		if message.ReplyToID != nil {
			replyIDs = append(replyIDs, *message.ReplyToID)
		}
	}

	replies, err := m.messageRepo.GetByIDs(ctx, replyIDs)
	if err != nil {
		return nil, err
	}

	replyMap := make(map[int]*response.ReplyMetadata)
	for _, reply := range replies {
		replyMap[reply.ID] = &response.ReplyMetadata{
			ID:       reply.ID,
			SenderID: reply.SenderID,
			Body:     reply.Body,
			Deleted:  reply.DeletedAt != nil,
		}
	}

	messageResp := make([]response.MessageResponse, len(messages))

	for i, message := range messages {
		messageAttachments := make([]response.Attachment, len(attachmentMap[message.ID]))

		for j, messageAttachment := range attachmentMap[message.ID] {
			object, err := m.objectRepo.GetByID(ctx, messageAttachment.ObjectID)
			if err != nil {
				return nil, err
			}
			messageAttachments[j] = response.Attachment{
				ObjectID: object.ID,
				Type: object.DeclaredType,
				Size: object.DeclaredSize,
				Filename: object.Filename,
			}
		}

		var replyMetadata *response.ReplyMetadata
		if message.ReplyToID != nil {
			replyMetadata = replyMap[*message.ReplyToID]
		}

		messageResp[i] = response.MessageResponse{
			ID:             message.ID,
			ConversationID: message.ConversationID,
			SenderID:       message.SenderID,
			Reply:          replyMetadata,
			Body:           message.Body,
			Deleted:        message.DeletedAt != nil,
			CreatedAt:      message.CreatedAt,
			Attachments:    messageAttachments,
		}
	}

	resp := response.PaginatedMessageResponse{
		Messages:       messageResp,
		NextCursor:     nextCursor,
		PreviousCursor: previousCursor,
	}

	return &resp, nil
}

func (m *messageService) MarkAsRead(ctx context.Context, userID, conversationID, messageID int) error {
	err := userInConversation(ctx, m.conversationRepo, conversationID, userID)

	if err != nil {
		return err
	}

	conversation, err := m.conversationRepo.GetByID(ctx, conversationID)

	if err != nil {
		return err
	}

	message, err := getMessageByID(ctx, m.messageRepo, m.objectRepo, messageID)

	if err != nil {
		return err
	}

	if message.ConversationID != conversation.ID {
		return &Error{
			Code:    ErrCodeBadRequest,
			Message: "message not in conversation",
		}
	}

	if _, err := userOwnsMessage(ctx, m.messageRepo, messageID, userID); err == nil {
		return &Error{
			Code:    ErrCodeBadRequest,
			Message: "Cannot read your own message",
		}
	}

	err = m.conversationRepo.UpdateLastMessageRead(ctx, userID, conversationID, messageID)

	if err != nil {
		return err
	}

	return nil
}

func (m *messageService) GetByID(ctx context.Context, userID, messageID int) (*response.MessageResponse, error) {
	message, err := getMessageByID(ctx, m.messageRepo, m.objectRepo, messageID)
	if err != nil {
		return nil, err
	}

	err = userInConversation(ctx, m.conversationRepo, message.ConversationID, userID)

	if err != nil {
		return nil, err
	}

	return message, nil
}

func userOwnsMessage(ctx context.Context, repo repository.MessageRepository, messageID, userID int) (*db.Message, error) {
	message, err := repo.GetByID(ctx, messageID)

	if err != nil {
		return nil, err
	}

	// sender doesn't own message
	if message.SenderID != userID {
		return nil, &Error{
			Code:    ErrCodeForbidden,
			Message: "user doesn't own message",
		}
	}

	return message, nil
}

func getMessageByID(ctx context.Context, messageRepo repository.MessageRepository, objectRepo repository.ObjectRepository, messageID int) (*response.MessageResponse, error) {
	message, err := messageRepo.GetByID(ctx, messageID)

	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		return nil, &Error{
			Code:    ErrCodeNotFound,
			Message: "message not found",
		}
	}

	attachments, err := messageRepo.GetAttachmentsByMessageIDs(ctx, []int{message.ID})

	if err != nil {
		return nil, err
	}

	attachmentsResp := make([]response.Attachment, len(attachments))

	for i, attachment := range attachments {
		object, err := objectRepo.GetByID(ctx, attachment.ObjectID)
			if err != nil {
				return nil, err
			}
			attachmentsResp[i] = response.Attachment{
				ObjectID: object.ID,
				Type: object.DeclaredType,
				Size: object.DeclaredSize,
				Filename: object.Filename,
			}
	}

	var replyMetadata *response.ReplyMetadata
	if message.ReplyToID != nil {
		reply, err := messageRepo.GetByID(ctx, *message.ReplyToID)
		if err != nil {
			return nil, err
		}

		replyMetadata = &response.ReplyMetadata{
			ID:       reply.ID,
			SenderID: reply.SenderID,
			Body:     reply.Body,
			Deleted:  reply.DeletedAt != nil,
		}
	}

	return &response.MessageResponse{
		ID:             message.ID,
		ConversationID: message.ConversationID,
		SenderID:       message.SenderID,
		Reply:          replyMetadata,
		Body:           message.Body,
		Deleted:        message.DeletedAt != nil,
		CreatedAt:      message.CreatedAt,
		Attachments:    attachmentsResp,
	}, nil
}
