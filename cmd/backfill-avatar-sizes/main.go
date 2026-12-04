package main

import (
	"app/internal/config"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"app/utils/db"
)

type stat struct {
	size     int64
	fileType string
}

var allowedTypes = map[string]bool{
	"application": true,
	"image":       true,
	"video":       true,
	"audio":       true,
}

func main() {
	ctx := context.Background()
	cfg := config.Load(".env")

	// get db conn
	dbPool, err := db.GetDBConn(ctx, cfg.DbURL)
	if err != nil {
		log.Fatal(err)
	}
	defer dbPool.Close()

	// begin transaction
	tx, err := beginTransaction(ctx, dbPool)
	if err != nil {
		log.Fatal(err)
	}
	defer tx.Rollback(ctx)

	// get backfilled objects url
	urls, err := getBackfilledObjectKeys(ctx, tx)
	if err != nil {
		log.Fatal(err)
	}

	// get stat for files in objects url
	// ignore missing files
	existingObjectsMap := make(map[string]stat)
	for _, url := range urls {
		fileStat, err := getExistingFileStats(cfg.UploadDir, url)
		if err == nil {
			existingObjectsMap[url] = *fileStat
		}
	}

	// backfill type and size for objects that exist
	err = backfillExistingObjects(ctx, tx, existingObjectsMap)
	if err != nil {
		tx.Rollback(ctx)
		log.Fatal(err)
	}

	// delete objects that are out of constraints
	// delete objects with null type or 0 size
	// delete objects with purpose 'avatar' and type 'not image'
	// delete objects with size greater than 100MB
	err = deleteOutOfConstraintsObjects(ctx, tx)
	if err != nil {
		tx.Rollback(ctx)
		log.Fatal(err)
	}

	// commit transaction
	err = tx.Commit(ctx)
	if err != nil {
		log.Fatal(err)
	}
}

func getBackfilledObjectKeys(ctx context.Context, tx pgx.Tx) ([]string, error) {
	query := `
		SELECT object_key FROM objects
	`

	var keys []string

	err := pgxscan.Select(ctx, tx, &keys, query)
	if err != nil {
		return nil, err
	}

	return keys, nil
}

func beginTransaction(ctx context.Context, dbPool *pgxpool.Pool) (pgx.Tx, error) {
	tx, err := dbPool.Begin(ctx)
	if err != nil {
		return nil, err
	}

	return tx, err
}

func getExistingFileStats(uploadDir string, url string) (*stat, error) {
	uploadPath := uploadDir + "/"

	path := uploadPath + url

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	buffer := make([]byte, 512)
	n, err := file.Read(buffer)
	if err != nil && err != io.EOF {
		return nil, err
	}

	mimeType, _, _ := strings.Cut(http.DetectContentType(buffer[:n]), "/")

	if !allowedTypes[mimeType] {
		return nil, errors.New("invalid file type")
	}

	return &stat{
		size:     info.Size(),
		fileType: mimeType,
	}, nil
}

func backfillExistingObjects(ctx context.Context, tx pgx.Tx, existingObjectsMap map[string]stat) error {
	n := len(existingObjectsMap)
	urls := make([]string, n)
	sizes := make([]int64, n)
	types := make([]string, n)

	i := 0
	for key, value := range existingObjectsMap {
		urls[i] = key
		sizes[i] = value.size
		types[i] = value.fileType
		i++
	}

	query := `
		UPDATE objects 
		SET declared_size = v.size,
			declared_type = v.type
		FROM unnest($1::text[], $2::bigint[], $3::text[]) AS v(key, size, type)
		WHERE object_key = v.key
	`

	_, err := tx.Exec(ctx, query, urls, sizes, types)
	if err != nil {
		return err
	}

	return nil
}

func deleteOutOfConstraintsObjects(ctx context.Context, tx pgx.Tx) error {
	query := `
		DELETE FROM objects
		WHERE (declared_type IS NULL OR declared_size = 0)
		OR (purpose = 'avatar' AND declared_type != 'image')
		OR declared_size > 104857600 --100MB
	`

	_, err := tx.Exec(ctx, query)

	if err != nil {
		return err
	}

	return nil
}
