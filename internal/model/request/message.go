package request

import ()

type MessageCreateRequest struct {
	ReplyToID   *int    `json:"reply_to_id"`
	Body        *string `json:"body"`
	Attachments []int   `json:"attachments,omitempty"`
}

type MessageEditRequest struct {
	Body string `json:"body"`
}
