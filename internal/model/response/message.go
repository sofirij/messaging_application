package response

import (
	"time"
)

type MessageResponse struct {
	ID             int            `json:"id"`
	ConversationID int            `json:"conversation_id"`
	SenderID       int            `json:"sender_id"`
	Reply          *ReplyMetadata `json:"reply"`
	Body           *string        `json:"body"`
	Deleted        bool           `json:"deleted"`
	CreatedAt      time.Time      `json:"created_at"`
	Attachments    []Attachment   `json:"attachments"`
}

type Attachment struct {
	ObjectID int `json:"object_id"`
	Type string `json:"file_type"`
	Size int64 `json:"file_size"`
	Filename string `json:"filename"`
}

type PaginatedMessageResponse struct {
	Messages       []MessageResponse `json:"messages"`
	NextCursor     *int              `json:"next_cursor"`
	PreviousCursor *int              `json:"previous_cursor"`
}

type ReplyMetadata struct {
	ID       int     `json:"id"`
	SenderID int     `json:"sender_id"`
	Body     *string `json:"body"`
	Deleted  bool    `json:"deleted"`
}
