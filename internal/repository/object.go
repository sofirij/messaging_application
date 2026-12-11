package repository

import (
	"context"

	"app/internal/model/db"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5/pgxpool"
)

type objectRepository struct {
	db *pgxpool.Pool
}

const pending = "pending"

type ObjectRepository interface {
	GetByID(ctx context.Context, id int) (*db.Object, error)
	GetByIDs(ctx context.Context, ids []int) ([]db.Object, error)
	AddWithStatusPending(ctx context.Context, userID int, key string, filename string, declaredType string, declaredSize int64, purpose string) (*db.Object, error)
	SetObjectStatus(ctx context.Context, id int, status string) (*db.Object, error)
}

func NewObjectRepository(db *pgxpool.Pool) ObjectRepository {
	return &objectRepository{db: db}
}

func (o *objectRepository) GetByIDs(ctx context.Context, ids []int) ([]db.Object, error) {
	query := `
		SELECT * FROM objects
		WHERE id = ANY($1)
	`

	var objects []db.Object

	err := pgxscan.Select(ctx, o.db, &objects, query, ids)
	if err != nil {
		return nil, err
	}

	return objects, nil
}

func (o *objectRepository) SetObjectStatus(ctx context.Context, id int, status string) (*db.Object, error) {
	query := `
		UPDATE objects
		SET status = $1, updated_at = NOW()
		WHERE id = $2
		RETURNING *
	`

	var object db.Object

	err := pgxscan.Get(ctx, o.db, &object, query, status, id)
	if err != nil {
		return nil, err
	}

	return &object, nil
}

func (o *objectRepository) AddWithStatusPending(ctx context.Context, userID int, key string, filename string, declaredType string, declaredSize int64, purpose string) (*db.Object, error) {
	query := `
		INSERT INTO objects
		(user_id, object_key, filename, declared_type, declared_size, status, purpose)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING *
	`

	var object db.Object

	err := pgxscan.Get(ctx, o.db, &object, query, userID, key, filename, declaredType, declaredSize, pending, purpose)

	if err != nil {
		return nil, err
	}

	return &object, nil
}

func (o *objectRepository) GetByID(ctx context.Context, id int) (*db.Object, error) {
	query := `
		SELECT * FROM objects
		WHERE id = $1
	`

	var object db.Object

	err := pgxscan.Get(ctx, o.db, &object, query, id)
	if err != nil {
		return nil, err
	}

	return &object, nil
}
