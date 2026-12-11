package objects

import (
	"context"

	modDB "app/internal/model/db"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5/pgxpool"
)

func GetObjects(ctx context.Context, db *pgxpool.Pool, status string) ([]modDB.Object, error) {
	query := `
		SELECT * FROM objects WHERE status = $1
	`

	var objects []modDB.Object

	err := pgxscan.Select(ctx, db, &objects, query, status)

	if err != nil {
		return nil, err
	}

	return objects, nil
}

// UpdateObjectStatus changes an object's status only if it is still in the from status.
// It returns false if the status was changed by something else in the meantime.
func UpdateObjectStatus(ctx context.Context, db *pgxpool.Pool, id int, from string, to string) (bool, error) {
	query := `
		UPDATE objects
		SET status = $1, updated_at = NOW()
		WHERE id = $2
		AND status = $3
	`

	tag, err := db.Exec(ctx, query, to, id, from)
	if err != nil {
		return false, err
	}

	return tag.RowsAffected() == 1, nil
}

// ObjectKey is the key of an object in its bucket.
func ObjectKey(object modDB.Object) string {
	return object.Purpose + "/" + object.Key
}
