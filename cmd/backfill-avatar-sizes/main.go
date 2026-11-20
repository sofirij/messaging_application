package main

import (
	"app/internal/config"
	"context"
	"log"
	"os"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5/pgxpool"
)

func run() error {
	cfg := config.Load(".env")
	ctx := context.Background()

	dbPool, err := pgxpool.New(context.Background(), cfg.DbURL)
	if err != nil {
		return err
	}
	defer dbPool.Close()

	err = dbPool.Ping(ctx)
	if err != nil {
		return err
	}
                                                                       
	tx, err := dbPool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	query := `
		SELECT object_key FROM objects WHERE declared_size = 0
	`

	var urls []string

	err = pgxscan.Select(ctx, tx, &urls, query)
	if err != nil {
		return err
	}
	
	stats := make([]int64, len(urls))

	uploadPath := cfg.UploadDir+"/"
	for i, url := range urls {
		info, err := os.Stat(uploadPath + url)
		if err != nil {
			return err
		}
		stats[i] = info.Size()
	}

	query = `
		UPDATE objects
		SET declared_size = v.size
		FROM unnest($1::text[], $2::bigint[]) AS v(key, size)
		WHERE object_key = v.key
	`

	_, err = tx.Exec(ctx, query, urls, stats)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func main() {
	err := run()

	if err != nil {
		log.Fatal(err)
	}
}