package config

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"log"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"

	myenv "app/utils/env"
)

type Config struct {
	AppEnv               string
	AppHost              string
	AppPort              string
	DbURL                string
	IsDevelopment        bool
	IsProduction         bool
	JWTPublicKey         ed25519.PublicKey
	JWTPrivateKey        ed25519.PrivateKey
	AccessTokenDuration  time.Duration
	RefreshTokenDuration time.Duration
	BcryptCost           int
	UploadDir            string
	AllowedOrigins       []string
	MinioEndpoint        string
	MinioAccessKeyID     string
	MinioSecretAccessKey string
	MinioUseSSL          bool
	PingInterval         time.Duration
	PongDelay            time.Duration
}

func Load(envFilePath string) *Config {
	err := godotenv.Load(envFilePath)
	if err != nil {
		log.Println("no .env file found, using system env vars")
	}

	env := myenv.GetEnv("APP_ENV", "development")

	publicKeyPath := myenv.GetEnv("JWT_PUBLIC_KEY_PATH", "")
	publicKey, err := loadPublicKey(publicKeyPath)

	if err != nil {
		log.Fatal(err)
	}

	privateKeyPath := myenv.GetEnv("JWT_PRIVATE_KEY_PATH", "")
	privateKey, err := loadPrivateKey(privateKeyPath)

	if err != nil {
		log.Fatal(err)
	}

	return &Config{
		AppEnv:               env,
		AppHost:              myenv.GetEnv("APP_HOST", "localhost"),
		AppPort:              myenv.GetEnv("APP_PORT", ":3000"),
		DbURL:                myenv.GetEnv("DB_URL", ""),
		IsDevelopment:        env != "production",
		IsProduction:         env == "production",
		JWTPrivateKey:        privateKey,
		JWTPublicKey:         publicKey,
		AccessTokenDuration:  myenv.GetDurationEnv("ACCESS_TOKEN_DURATION", time.Minute*15),
		RefreshTokenDuration: myenv.GetDurationEnv("REFRESH_TOKEN_DURATION", time.Hour*24*7),
		BcryptCost:           myenv.GetIntEnv("BCRYPT_COST", 12),
		UploadDir:            myenv.GetEnv("UPLOAD_DIR", "./uploads"),
		AllowedOrigins:       strings.Split(myenv.GetEnv("ALLOWED_ORIGINS", ""), " "),
		MinioEndpoint:        myenv.GetEnv("MINIO_ENDPOINT", ""),
		MinioAccessKeyID:     myenv.GetEnv("MINIO_ACCESS_KEY_ID", ""),
		MinioSecretAccessKey: myenv.GetEnv("MINIO_SECRET_ACCESS_KEY", ""),
		MinioUseSSL:          myenv.GetBoolEnv("MINIO_USE_SSL", false),
		PingInterval:         myenv.GetDurationEnv("PING_INTERVAL", 15*time.Second),
		PongDelay:            myenv.GetDurationEnv("PONG_DELAY", 15*time.Second),
	}
}

func loadPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	block, _ := pem.Decode(data)
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)

	if err != nil {
		return nil, err
	}

	return key.(ed25519.PrivateKey), nil
}

func loadPublicKey(path string) (ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	block, _ := pem.Decode(data)
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}

	return key.(ed25519.PublicKey), nil
}
