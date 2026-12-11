// delete unattached objects from both the pending and attached buckets
package main

import (
	"context"
	"errors"
	"log"

	"app/cmd/cron/utils/objects"
	"app/internal/config"
	"app/utils/db"
	"app/utils/mc"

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

	// get unattached objects
	unattachedObjects, err := objects.GetObjects(ctx, db, "unattached")
	if err != nil {
		return err
	}

	removed := 0

	// an unattached object can be in either bucket, so remove it from both.
	// removing a key that doesn't exist succeeds, so only real failures return an error.
	for _, object := range unattachedObjects {
		key := objects.ObjectKey(object)

		failed := false
		for _, bucket := range []string{"pending", "attached"} {
			err := minioClient.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})
			if err != nil {
				log.Printf("failed to remove unattached object id=%d key=%s from %s: %v", object.ID, key, bucket, err)
				failed = true
			}
		}

		// keep it unattached so the next run tries again
		if failed {
			continue
		}

		updated, err := objects.UpdateObjectStatus(ctx, db, object.ID, "unattached", "deleted")
		if err != nil {
			log.Printf("removed unattached object id=%d key=%s but failed to mark it deleted: %v", object.ID, key, err)
			continue
		}
		if !updated {
			log.Printf("removed unattached object id=%d key=%s but its status changed before it could be marked deleted", object.ID, key)
			continue
		}

		removed++
		log.Printf("removed unattached object id=%d key=%s", object.ID, key)
	}

	log.Printf("removed %d of %d unattached objects", removed, len(unattachedObjects))

	return nil
}
