package main

import (
	"context"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strings"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"app/internal/config"
	"app/utils/db"
	"app/utils/env"
)

type objectInfo struct {
	Key string `db:"object_key"`
	Purpose string `db:"purpose"`
	Filename string `db:"filename"`
}

func main() {
	// load env variables
	ctx := context.Background()
	cfg := config.Load(".env")

	endpoint := env.GetEnv("MINIO_ENDPOINT", "")
	accessKeyID := env.GetEnv("MINIO_ACCESS_KEY_ID", "")
	secretAccessKey := env.GetEnv("MINIO_SECRET_ACCESS_KEY", "")

	if endpoint == "" || accessKeyID == "" || secretAccessKey == "" {
		log.Fatal("missing minio credentials")
	}
	
	useSSL := env.GetBoolEnv("MINIO_USE_SSL", false)

	// connect mc client
	mc, err := initMinioClient(endpoint, accessKeyID, secretAccessKey, useSSL)
	if err != nil {
		log.Fatal(err)
	}

	// get db conn
	db, err := db.GetDBConn(ctx, cfg.DbURL)
	if err != nil {
		log.Fatal(err)
	}
	
	// get objects to move from objects table
	objects, err := getObjectKeys(ctx, db)
	if err != nil {
		log.Fatal(err)
	}

	// loop to put object in aistor
	for _, object := range objects {
		err := putObject(ctx, mc, object, cfg.UploadDir)
		if err != nil {
			log.Println(err)
		}
	}
}

func initMinioClient(endpoint string, accessKeyID string, secretAccessKey string, useSSL bool) (*minio.Client, error) {
	minioClient, err := minio.New(endpoint, &minio.Options{
		Creds: credentials.NewStaticV4(accessKeyID, secretAccessKey, ""),
		Secure: useSSL,
	})

	if err != nil {
		return nil, err
	}

	return minioClient, nil
}

func getObjectKeys(ctx context.Context, db *pgxpool.Pool) ([]objectInfo, error) {
	query := `
		SELECT object_key, purpose, filename FROM objects
	`

	var keys []objectInfo

	err := pgxscan.Select(ctx, db, &keys, query)

	if err != nil {
		return nil, err
	}

	return keys, nil
}

func putObject(ctx context.Context, mc *minio.Client, object objectInfo, uploadPath string) error {
	path := uploadPath + "/" + object.Key
	key := object.Purpose + "/" + object.Key
	log.Println("Uploading " + key)

	file, err := os.Open(path)
	
	if err != nil {
		return err
	}
	defer file.Close()

	buffer := make([]byte, 512)
	n, err := file.Read(buffer)

	if err != nil && err != io.EOF {
		return err
	}

	_, err = file.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}

	mimeType := http.DetectContentType(buffer[:n])
	prefixType, _, _ := strings.Cut(mimeType, "/")

	stat, err := os.Stat(path)
	if err != nil {
		return err
	}

	var contentDisposition string 
	if prefixType == "application" {
		contentDisposition = mime.FormatMediaType("attachment", map[string]string{"filename": object.Filename})
		if contentDisposition == "" {
			contentDisposition = "attachment"
		}
	} else {
		contentDisposition = "inline"
	}

	_, err = mc.PutObject(ctx, "attached", key, file, stat.Size(), minio.PutObjectOptions{
		ContentType: mimeType,
		CacheControl: "private, max-age=31536000, immutable",
		ContentDisposition: contentDisposition,
	})

	if err != nil {
		return err
	}

	log.Println("Uploaded " + key)

	return nil
}