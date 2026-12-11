// delete rejected objects from the pending bucket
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

	// get rejected objects
	rejectedObjects, err := objects.GetObjects(ctx, db, "rejected")
	if err != nil {
		return err
	}

	removed := 0

	// delete rejected objects from the pending bucket, then mark them deleted
	for _, object := range rejectedObjects {
		key := objects.ObjectKey(object)

		err := minioClient.RemoveObject(ctx, "pending", key, minio.RemoveObjectOptions{})
		if err != nil {
			log.Printf("failed to remove rejected object id=%d key=%s: %v", object.ID, key, err)
			continue
		}

		updated, err := objects.UpdateObjectStatus(ctx, db, object.ID, "rejected", "deleted")
		if err != nil {
			log.Printf("removed rejected object id=%d key=%s but failed to mark it deleted: %v", object.ID, key, err)
			continue
		}
		if !updated {
			log.Printf("removed rejected object id=%d key=%s but its status changed before it could be marked deleted", object.ID, key)
			continue
		}

		removed++
		log.Printf("removed rejected object id=%d key=%s", object.ID, key)
	}

	log.Printf("removed %d of %d rejected objects", removed, len(rejectedObjects))

	return nil
}
