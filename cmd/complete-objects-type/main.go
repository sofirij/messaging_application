package main

import (
	"context"
	"errors"
	"log"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"

	"app/internal/config"
	modDB "app/internal/model/db"
	"app/utils/db"
	"app/utils/mc"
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
	objects, err := getObjects(ctx, db)
	if err != nil {
		return err
	}

	tx, err := db.Begin(ctx)

	if err != nil {
		return err
	}

	defer tx.Rollback(ctx)

	// all objects have already been attached
	for _, object := range objects {
		stat, err := minioClient.StatObject(ctx, "attached", object.Purpose+"/"+object.Key, minio.StatObjectOptions{})
		if err != nil {
			return err
		}

		err = setContentType(ctx, tx, object.ID, stat.ContentType)

		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func setContentType(ctx context.Context, db pgx.Tx, id int, contentType string) error {
	query := `
		UPDATE objects
		SET declared_type = $1
		WHERE id = $2
	`
	_, err := db.Exec(ctx, query, contentType, id)

	if err != nil {
		return err
	}

	return nil
}

func getObjects(ctx context.Context, db *pgxpool.Pool) ([]modDB.Object, error) {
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
