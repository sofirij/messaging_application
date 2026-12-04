package main

import (
	"app/internal/config"
	modDB "app/internal/model/db"
	"app/utils/db"
	"app/utils/mc"
	"context"
	"errors"
	"log"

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
	// load env variables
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

	// get objects
	objects, err := getObjectKeys(ctx, db)
	if err != nil {
		return err
	}

	for _, object := range objects {
		key := object.Purpose + "/" + object.Key
		stat, err := minioClient.StatObject(ctx, "attached", key, minio.StatObjectOptions{})
		if err != nil {
			return err
		}

		// get the stat of the object
		srcOpts := minio.CopySrcOptions{
			Bucket: "attached",
			Object: key,
		}

		// remove content-disposition, cache-control metadata
		dstOpts := minio.CopyDestOptions{
			Bucket:          "attached",
			Object:          key,
			ReplaceMetadata: true,
			ContentType:     stat.ContentType,
		}

		// copy and replace the object
		_, err = minioClient.CopyObject(ctx, dstOpts, srcOpts)
		if err != nil {
			return err
		}
	}

	return nil
}

func getObjectKeys(ctx context.Context, db *pgxpool.Pool) ([]modDB.Object, error) {
	query := `
		SELECT * FROM objects
	`

	var objects []modDB.Object

	err := pgxscan.Select(ctx, db, &objects, query)

	if err != nil {
		return nil, err
	}

	return objects, nil
}
