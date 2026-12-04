package db

import (
	"time"
)

type Object struct {
	ID           int        `db:"id"`
	UserID       int        `db:"user_id"`
	Key          string     `db:"object_key"`
	Filename     string     `db:"filename"`
	DeclaredType string     `db:"declared_type"`
	DeclaredSize int64      `db:"declared_size"`
	Status       string     `db:"status"`
	Purpose      string     `db:"purpose"`
	CreatedAt    *time.Time `db:"created_at"`
	UpdatedAt    *time.Time `db:"updated_at"`
}
