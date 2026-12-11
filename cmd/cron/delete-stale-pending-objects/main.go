// delete stale pending objects from the pending bucket
package main

import (
	"context"
	"errors"
	"log"

	"app/cmd/cron/utils/objects"
	"app/internal/config"
	modDB "app/internal/model/db"
	"app/utils/db"
	"app/utils/mc"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
)

func main() {
	err := run()

	if err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx := context.Background()
	cfg := config.Load(".env")

	endpoint := cfg.MinioEndpoint
	accessKeyID := cfg.MinioAccessKeyID
	secretAccessKey := cfg.MinioSecretAccessKey
	useSSL := cfg.MinioUseSSL

	if endpoint == "" || accessKeyID == "" || secretAccessKey == "" {
		return errors.New("missing minio credentials")
	}

	// connect minioClient client
	minioClient, err := mc.InitMinioClient(endpoint, accessKeyID, secretAccessKey, useSSL)
	if err != nil {
		return err
	}

	// get db conn
	db, err := db.GetDBConn(ctx, cfg.DbURL)
	if err != nil {
		return err
	}
	defer db.Close()

	// mark stale pending objects as rejected before touching their files,
	// so a verify request that arrives now fails instead of verifying a file that is about to be removed
	staleObjects, err := rejectStaleObjects(ctx, db)
	if err != nil {
		return err
	}

	removed := 0

	// delete stale objects from the pending bucket, then mark them deleted.
	// if removing fails the object stays rejected, so the delete-rejected-objects job retries it.
	for _, object := range staleObjects {
		key := objects.ObjectKey(object)

		err := minioClient.RemoveObject(ctx, "pending", key, minio.RemoveObjectOptions{})
		if err != nil {
			log.Printf("failed to remove stale pending object id=%d key=%s, left as rejected: %v", object.ID, key, err)
			continue
		}

		updated, err := objects.UpdateObjectStatus(ctx, db, object.ID, "rejected", "deleted")
		if err != nil {
			log.Printf("removed stale pending object id=%d key=%s but failed to mark it deleted: %v", object.ID, key, err)
			continue
		}
		if !updated {
			log.Printf("removed stale pending object id=%d key=%s but its status changed before it could be marked deleted", object.ID, key)
			continue
		}

		removed++
		log.Printf("removed stale pending object id=%d key=%s", object.ID, key)
	}

	log.Printf("removed %d of %d stale pending objects", removed, len(staleObjects))

	return nil
}

// rejectStaleObjects marks pending objects older than an hour as rejected and returns them
func rejectStaleObjects(ctx context.Context, db *pgxpool.Pool) ([]modDB.Object, error) {
	query := `
		UPDATE objects
		SET status = 'rejected', updated_at = NOW()
		WHERE status = 'pending'
		AND updated_at < NOW() - INTERVAL '1 hour'
		RETURNING *
	`

	var objects []modDB.Object

	err := pgxscan.Select(ctx, db, &objects, query)

	if err != nil {
		return nil, err
	}

	return objects, nil
}
