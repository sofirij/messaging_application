package response

import (
	"time"
)

type UserResponse struct {
	ID         int        `json:"id"`
	Username   string     `json:"username"`
	AvatarID   *int    `json:"avatar_id"`
	IsOnline   bool       `json:"is_online"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	CreatedAt  time.Time  `json:"created_at"`
}
