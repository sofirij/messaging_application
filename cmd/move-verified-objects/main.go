package main

import (
	"context"
	"errors"
	"log"

	"app/internal/config"
	modDB "app/internal/model/db"
	"app/utils/db"
	"app/utils/mc"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
)

// move verified objects to the attached bucket
func main() {
	err := run()
	if err != nil {
		log.Fatal(err)
	}
}

func run() error {
	// get the objects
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


	// get verified objects 
	verifiedObjects, err := getVerifiedObjects(ctx, db)
	if err != nil {
		return err
	}

	movedObjects := make([]modDB.Object, 0)

	// copy verified objects to the attached bucket
	// log any errors in moving the objects
	for _, object := range verifiedObjects {
		key := object.Purpose + "/" + object.Key

		srcOpts := minio.CopySrcOptions{
			Bucket: "pending",
			Object: key,
		}

		dstOpts := minio.CopyDestOptions{
			Bucket: "attached",
			Object: key,
		}

		_, err = minioClient.CopyObject(ctx, dstOpts, srcOpts)
		if err != nil {
			log.Println(err)
		} else {
			movedObjects = append(movedObjects, object)
		}
	}


	// run final check to update status of only objects that were moved
	for _, object := range movedObjects {
		err := updateObjectStatus(ctx, db, object.ID, "attached")
		log.Println(err)
	}


	// delete the moved objects from the pending bucket
	for _, object := range movedObjects {
		key := object.Purpose + "/" + object.Key
		err := minioClient.RemoveObject(ctx, "pending", key, minio.RemoveObjectOptions{})
		if err != nil {
			log.Println(err)
		}
	}

	return nil
}

func updateObjectStatus(ctx context.Context, db *pgxpool.Pool, id int, status string) error {
	query := `
		UPDATE objects 
		SET status = $1, updated_at = NOW()
		WHERE id = $2
	`

	_, err := db.Exec(ctx, query, status, id)
	if err != nil {
		return err
	}

	return nil
}

func getVerifiedObjects(ctx context.Context, db *pgxpool.Pool) ([]modDB.Object, error) {
	query := `
		SELECT * FROM objects WHERE status = 'verified'
	`

	var objects []modDB.Object

	err := pgxscan.Select(ctx, db, &objects, query)

	if err != nil {
		return nil, err
	}

	return objects, nil
}