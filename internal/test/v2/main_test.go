package v2

import (
	"context"
	"log"
	"net"
	"os"
	"testing"
	"time"

	"app/internal/config"
	"app/internal/handler"
	"app/internal/middleware"
	"app/internal/repository"
	"app/internal/router"
	"app/internal/service"
	"app/utils/db"
	"app/utils/mc"

	"github.com/gofiber/fiber/v3"
	recoverer "github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/storage/memory/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"golang.org/x/crypto/bcrypt"
)

const envFilePath = "../../../.env.test"

// Bucket names the object service uses.
const (
	pendingBucket  = "pending"
	attachedBucket = "attached"
)

var (
	dbPool      *pgxpool.Pool
	cfg         *config.Config
	minioClient *minio.Client

	testCfg = fiber.TestConfig{
		Timeout:       5 * time.Second,
		FailOnTimeout: true,
	}
)

func TestMain(m *testing.M) {
	cfg = config.Load(envFilePath)

	// Hashing at the real cost makes every register and login slow.
	// The cost doesn't change behaviour, so use the minimum in tests.
	cfg.BcryptCost = bcrypt.MinCost

	var err error
	dbPool, err = db.GetDBConn(context.Background(), cfg.DbURL)
	if err != nil {
		log.Fatalf("connect to test database: %v", err)
	}

	// MinIO is optional: without MINIO_* settings in .env.test the object
	// tests are skipped and the object service gets a nil client.
	if cfg.MinioEndpoint != "" {
		minioClient, err = mc.InitMinioClient(cfg.MinioEndpoint, cfg.MinioAccessKeyID, cfg.MinioSecretAccessKey, cfg.MinioUseSSL)
		if err != nil {
			log.Fatalf("create minio client: %v", err)
		}
		if err := ensureBuckets(context.Background()); err != nil {
			log.Fatalf("prepare minio buckets: %v", err)
		}
	}

	code := m.Run()
	dbPool.Close()
	os.Exit(code)
}

// setupApp builds the app the same way cmd/server does, on a clean database
// and, when MinIO is configured, empty buckets.
func setupApp(t *testing.T) *fiber.App {
	t.Helper()

	truncateTables(t)
	if minioClient != nil {
		emptyBuckets(t)
	}

	app := fiber.New(fiber.Config{
		BodyLimit: 100 * 1024 * 1024,
	})

	storage := memory.New(memory.Config{
		GCInterval: 1 * time.Second,
	})

	userRepo := repository.NewUserRepository(dbPool)
	messageRepo := repository.NewMessageRepository(dbPool)
	conversationRepo := repository.NewConversationRepository(dbPool)
	objectRepo := repository.NewObjectRepository(dbPool)

	messageService := service.NewMessageService(messageRepo, conversationRepo, objectRepo)
	hubService := service.NewHubService(conversationRepo, userRepo, messageService)
	userService := service.NewUserService(userRepo, objectRepo, hubService, cfg)
	conversationService := service.NewConversationService(conversationRepo, userRepo, messageRepo, objectRepo, hubService)
	ticketService := service.NewTicketService(storage)
	objectService := service.NewObjectService(objectRepo, messageRepo, conversationRepo, minioClient)

	go hubService.Run()
	t.Cleanup(hubService.Stop)

	// Not in cmd/server: turns a handler panic into a 500 so one bug fails
	// one test instead of crashing the whole run.
	app.Use(recoverer.New())
	app.Use(middleware.CORS(cfg.AllowedOrigins))

	userHandler := handler.NewUserHandler(userService, cfg.AccessTokenDuration, cfg.RefreshTokenDuration)
	conversationHandler := handler.NewConversationHandler(conversationService, hubService)
	messageHandler := handler.NewMessageHandler(messageService, hubService)
	wsHandler := handler.NewWSHandler(hubService, ticketService, cfg.PingInterval, cfg.PongDelay)
	objectHandler := handler.NewObjectHandler(objectService)

	v1 := app.Group("/api/v1")
	router.RegisterUserRoutes(v1, userHandler, cfg)
	router.RegisterConversationRoutes(v1, conversationHandler, messageHandler, cfg)
	router.RegisterMessageRoutes(v1, messageHandler, cfg)
	router.RegisterWSRoutes(v1, wsHandler, ticketService, cfg)
	router.RegisterAuthRoutes(v1, userHandler, cfg)
	router.RegisterObjectRoutes(v1, objectHandler, cfg)

	return app
}

// startServer serves the app on a free local port, for tests that need a
// real connection (WebSockets). It returns the host:port to dial.
func startServer(t *testing.T, app *fiber.App) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	go func() {
		_ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true})
	}()

	// Registered after setupApp's cleanup, so it runs first: the server
	// stops before the hub does.
	t.Cleanup(func() {
		_ = app.ShutdownWithTimeout(2 * time.Second)
	})

	return ln.Addr().String()
}

func truncateTables(t *testing.T) {
	t.Helper()

	query := `
		TRUNCATE TABLE message_attachments, messages, conversation_members,
		conversations, objects, refresh_tokens, users
		RESTART IDENTITY CASCADE
	`

	// Broadcasts from the previous test can still be finishing, so retry
	// briefly instead of failing on a lock conflict.
	var err error
	for range 5 {
		if _, err = dbPool.Exec(context.Background(), query); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("truncate tables: %v", err)
}

func ensureBuckets(ctx context.Context) error {
	for _, bucket := range []string{pendingBucket, attachedBucket} {
		exists, err := minioClient.BucketExists(ctx, bucket)
		if err != nil {
			return err
		}
		if !exists {
			if err := minioClient.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
				return err
			}
		}
	}
	return nil
}

func emptyBuckets(t *testing.T) {
	t.Helper()

	ctx := context.Background()
	for _, bucket := range []string{pendingBucket, attachedBucket} {
		for obj := range minioClient.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true}) {
			if obj.Err != nil {
				t.Fatalf("list %s: %v", bucket, obj.Err)
			}
			if err := minioClient.RemoveObject(ctx, bucket, obj.Key, minio.RemoveObjectOptions{}); err != nil {
				t.Fatalf("remove %s/%s: %v", bucket, obj.Key, err)
			}
		}
	}
}
