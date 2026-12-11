package service

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"time"

	"app/internal/config"
	"app/internal/model/request"
	"app/internal/model/response"
	"app/internal/repository"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

var usernameRegex = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)

const (
	minPasswordLength = 8
	maxPasswordLength = 72
	minUsernameLength = 3
	maxUsernameLength = 15
	queryLimit        = 100
)

type UserService interface {
	Register(ctx context.Context, req request.UserAuthRequest) error
	Login(ctx context.Context, req request.UserAuthRequest) (*response.UserResponse, string, string, error)
	Logout(ctx context.Context, token string) error
	RefreshToken(ctx context.Context, token string) (string, string, error)
	SoftDelete(ctx context.Context, userID int) error
	UpdateAvatarID(ctx context.Context, userID int, req request.UserAvatarRequest) error
	UpdateUsername(ctx context.Context, userID int, req request.UserUsernameRequest) error
	UpdateLastSeenAt(ctx context.Context, userID int) (*response.UserResponse, error)
	GetByID(ctx context.Context, userID int) (*response.UserResponse, error)
	SearchByUsername(ctx context.Context, userID int, query string) ([]response.UserResponse, error)
}

type userService struct {
	userRepo             repository.UserRepository
	objectRepo           repository.ObjectRepository
	accessTokenDuration  time.Duration
	refreshTokenDuration time.Duration
	bcryptCost           int
	hub                  HubService
	key                  ed25519.PrivateKey
}

func NewUserService(userRepo repository.UserRepository, objectRepo repository.ObjectRepository, hub HubService, cfg *config.Config) UserService {
	return &userService{
		userRepo:             userRepo,
		objectRepo:           objectRepo,
		key:                  cfg.JWTPrivateKey,
		accessTokenDuration:  cfg.AccessTokenDuration,
		refreshTokenDuration: cfg.RefreshTokenDuration,
		bcryptCost:           cfg.BcryptCost,
		hub:                  hub,
	}
}

/*
validate username and password
validate non duplicate username
create user
*/
func (u *userService) Register(ctx context.Context, req request.UserAuthRequest) error {

	err := validateUsername(req.Username)

	if err != nil {
		return err
	}

	err = validatePassword(req.Password)

	if err != nil {
		return err
	}

	existingUser, err := u.userRepo.GetByUsername(ctx, req.Username)

	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	// duplicate username
	if existingUser != nil {
		return &Error{
			Code:    ErrCodeConflict,
			Message: "username already taken",
		}
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), u.bcryptCost)
	if err != nil {
		return err
	}

	_, err = u.userRepo.Create(ctx, req.Username, string(passwordHash))
	if err != nil {
		return err
	}

	return nil
}

func (u *userService) Login(ctx context.Context, req request.UserAuthRequest) (*response.UserResponse, string, string, error) {
	user, err := u.userRepo.GetByUsername(ctx, req.Username)

	// user doesn't exist
	// cannot login to deleted user
	if errors.Is(err, pgx.ErrNoRows) || user.DeletedAt != nil {
		return nil, "", "", &Error{
			Code:    ErrCodeBadRequest,
			Message: "invalid username or password",
		}
	}

	if err != nil {
		return nil, "", "", err
	}

	err = bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password))

	// invalid password
	if err != nil {
		return nil, "", "", &Error{
			Code:    ErrCodeBadRequest,
			Message: "invalid username or password",
		}
	}

	accessToken, _, err := generateJWT(user.ID, u.key, u.accessTokenDuration)

	if err != nil {
		return nil, "", "", err
	}

	refreshToken, expiresAt, err := generateJWT(user.ID, u.key, u.refreshTokenDuration)

	if err != nil {
		return nil, "", "", err
	}

	tokenHash := hashToken(refreshToken)

	_, err = u.userRepo.CreateRefreshToken(ctx, user.ID, tokenHash, *expiresAt)

	if err != nil {
		return nil, "", "", err
	}

	resp := response.UserResponse{
		ID:         user.ID,
		Username:   user.Username,
		AvatarID:   user.AvatarID,
		IsOnline:   u.hub.IsOnline(user.ID),
		LastSeenAt: user.LastSeenAt,
		CreatedAt:  user.CreatedAt,
	}

	return &resp, accessToken, refreshToken, nil
}

/*
delete refresh token for user on a specific device
*/
func (u *userService) Logout(ctx context.Context, token string) error {
	tokenHash := hashToken(token)
	return u.userRepo.DeleteRefreshToken(ctx, tokenHash)
}

/*
revoke expired refresh token, renew access and refresh token
*/
func (u *userService) RefreshToken(ctx context.Context, token string) (string, string, error) {
	tokenHash := hashToken(token)

	refreshToken, err := u.userRepo.GetRefreshToken(ctx, tokenHash)

	// refresh token is expired
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", &Error{
			Code:    ErrCodeUnauthorized,
			Message: "expired token",
		}
	}

	if err != nil {
		return "", "", err
	}

	accessTokenString, _, err := generateJWT(refreshToken.UserID, u.key, u.accessTokenDuration)

	if err != nil {
		return "", "", err
	}

	refreshTokenString, expiresAt, err := generateJWT(refreshToken.UserID, u.key, u.refreshTokenDuration)

	if err != nil {
		return "", "", err
	}

	newTokenHash := hashToken(refreshTokenString)

	err = u.userRepo.UpdateRefreshToken(ctx, refreshToken.UserID, refreshToken.TokenHash, newTokenHash, *expiresAt)

	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		return "", "", &Error{
			Code:    ErrCodeUnauthorized,
			Message: "invalid refresh token",
		}
	}

	if err != nil {
		return "", "", err
	}

	return accessTokenString, refreshTokenString, nil
}

/*
soft delete user and delete user's refresh tokens
*/
func (u *userService) SoftDelete(ctx context.Context, userID int) error {
	err := u.userRepo.DeleteAllRefreshTokens(ctx, userID)

	if err != nil {
		return err
	}

	return u.userRepo.SoftDelete(ctx, userID)
}

func (u *userService) UpdateAvatarID(ctx context.Context, userID int, req request.UserAvatarRequest) error {
	// must be a verified avatar object that was created by the user
	if req.AvatarID != nil {
		err := verifyAvatarObject(ctx, u.objectRepo, userID, *req.AvatarID)
		if err != nil {
			return err
		}
	}

	// delete previous avatar if needed
	user, err := u.userRepo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if user.AvatarID != nil {
		u.objectRepo.SetObjectStatus(ctx, *user.AvatarID, unattached)
	}

	_, err = u.userRepo.UpdateAvatarID(ctx, userID, req.AvatarID)

	if err != nil {
		return err
	}

	return nil
}

func (u *userService) UpdateUsername(ctx context.Context, userID int, req request.UserUsernameRequest) error {
	err := validateUsername(req.Username)

	if err != nil {
		return err
	}

	existingUser, err := u.userRepo.GetByUsername(ctx, req.Username)

	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	// duplicate username
	if existingUser != nil {
		return &Error{
			Code:    ErrCodeConflict,
			Message: "username already taken",
		}
	}

	_, err = u.userRepo.UpdateUsername(ctx, userID, req.Username)

	if err != nil {
		return err
	}

	return nil
}

func (u *userService) GetByID(ctx context.Context, userID int) (*response.UserResponse, error) {
	user, err := u.userRepo.GetByID(ctx, userID)

	if err != nil {
		return nil, err
	}

	resp := response.UserResponse{
		ID:         user.ID,
		Username:   user.Username,
		AvatarID:   user.AvatarID,
		IsOnline:   u.hub.IsOnline(user.ID),
		LastSeenAt: user.LastSeenAt,
		CreatedAt:  user.CreatedAt,
	}

	return &resp, nil
}

func (u *userService) SearchByUsername(ctx context.Context, userID int, query string) ([]response.UserResponse, error) {
	users, err := u.userRepo.SearchByUsername(ctx, query, queryLimit)

	if err != nil {
		return nil, err
	}

	resp := make([]response.UserResponse, len(users))

	for i, user := range users {
		resp[i] = response.UserResponse{
			ID:         user.ID,
			Username:   user.Username,
			AvatarID:   user.AvatarID,
			IsOnline:   u.hub.IsOnline(user.ID),
			LastSeenAt: user.LastSeenAt,
			CreatedAt:  user.CreatedAt,
		}
	}

	return resp, nil
}

func (u *userService) UpdateLastSeenAt(ctx context.Context, userID int) (*response.UserResponse, error) {
	user, err := u.userRepo.UpdateLastSeenAt(ctx, userID)

	if err != nil {
		return nil, err
	}

	resp := response.UserResponse{
		ID:         user.ID,
		Username:   user.Username,
		AvatarID:   user.AvatarID,
		IsOnline:   u.hub.IsOnline(user.ID),
		LastSeenAt: user.LastSeenAt,
		CreatedAt:  user.CreatedAt,
	}

	return &resp, nil
}

func validateUsername(username string) error {
	if len(username) < minUsernameLength {
		return &Error{
			Code:    ErrCodeBadRequest,
			Message: "username too short",
		}
	}

	if len(username) > maxUsernameLength {
		return &Error{
			Code:    ErrCodeBadRequest,
			Message: "username too long",
		}
	}

	matched := usernameRegex.MatchString(username)

	// invalid username
	if !matched {
		return &Error{
			Code:    ErrCodeBadRequest,
			Message: "invalid username",
		}
	}

	return nil
}

func validatePassword(password string) error {
	if len(password) < minPasswordLength {
		return &Error{
			Code:    ErrCodeBadRequest,
			Message: "password too short",
		}
	}

	if len(password) > maxPasswordLength {
		return &Error{
			Code:    ErrCodeBadRequest,
			Message: "password too long",
		}
	}

	return nil
}

func generateJWT(userID int, key ed25519.PrivateKey, duration time.Duration) (string, *time.Time, error) {
	iat := time.Now().Unix()
	exp := time.Now().Add(duration).Unix()

	claims := jwt.MapClaims{
		"sub": userID,
		"exp": exp,
		"iat": iat,
		"jti": uuid.New().String(),
	}

	token := jwt.NewWithClaims(&jwt.SigningMethodEd25519{}, claims)

	tokenString, err := token.SignedString(key)

	if err != nil {
		return "", nil, err
	}

	expiresAt := time.Unix(exp, 0)

	return tokenString, &expiresAt, nil
}

func hashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
