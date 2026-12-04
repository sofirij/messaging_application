package request

import ()

type UserAuthRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type UserAvatarRequest struct {
	AvatarID *int `json:"avatar_id"`
}

type UserUsernameRequest struct {
	Username string `json:"username"`
}

type UserPasswordRequest struct {
	Password string `json:"password"`
}
