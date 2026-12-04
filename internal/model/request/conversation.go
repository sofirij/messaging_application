package request

import ()

type ConversationCreateRequest struct {
	Type    string  `json:"type"`
	Name    *string `json:"name"`
	UserIDs []int   `json:"user_ids"`
}

type ConversationRenameRequest struct {
	Name string `json:"name"`
}

type ConversationAvatarRequest struct {
	AvatarID *int `json:"avatar_id"`
}

type ConversationAddMemberRequest struct {
	UserIDs []int `json:"user_ids"`
}
