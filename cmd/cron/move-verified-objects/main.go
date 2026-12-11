// move verified objects to the attached bucket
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

	// get verified objects
	verifiedObjects, err := objects.GetObjects(ctx, db, "verified")
	if err != nil {
		return err
	}

	moved := 0

	// copy each verified object to the attached bucket, mark it attached, then remove it from the pending bucket
	for _, object := range verifiedObjects {
		key := objects.ObjectKey(object)

		srcOpts := minio.CopySrcOptions{
			Bucket: "pending",
			Object: key,
		}

		dstOpts := minio.CopyDestOptions{
			Bucket: "attached",
			Object: key,
		}

		_, err := minioClient.CopyObject(ctx, dstOpts, srcOpts)
		if err != nil {
			log.Printf("failed to copy verified object id=%d key=%s to attached: %v", object.ID, key, err)
			continue
		}

		// only mark it attached if it is still verified.
		// if it was unattached in the meantime, delete-unattached-objects removes it from both buckets.
		updated, err := objects.UpdateObjectStatus(ctx, db, object.ID, "verified", "attached")
		if err != nil {
			// keep the pending copy so the next run tries again
			log.Printf("copied verified object id=%d key=%s but failed to mark it attached: %v", object.ID, key, err)
			continue
		}
		if !updated {
			log.Printf("copied verified object id=%d key=%s but its status changed before it could be marked attached", object.ID, key)
		}

		err = minioClient.RemoveObject(ctx, "pending", key, minio.RemoveObjectOptions{})
		if err != nil {
			log.Printf("moved verified object id=%d key=%s but failed to remove it from pending: %v", object.ID, key, err)
			continue
		}

		if updated {
			moved++
			log.Printf("moved verified object id=%d key=%s to attached", object.ID, key)
		}
	}

	log.Printf("moved %d of %d verified objects", moved, len(verifiedObjects))

	return nil
}
