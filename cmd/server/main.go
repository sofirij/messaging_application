package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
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
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/gofiber/storage/memory/v2"
)

const (
	envFilePath        = ".env"
)

func main() {
	cfg := config.Load(envFilePath)

	log.Printf("starting in %s mode\n", cfg.AppEnv)

	app := fiber.New(fiber.Config{
		AppName:      "MyApp",
		IdleTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
		ReadTimeout:  5 * time.Second,
		BodyLimit:    100 * 1024 * 1024,
	})

	// initialize db connection
	// todo configure db connection
	dbPool, err := db.GetDBConn(context.Background(), cfg.DbURL)
	if err != nil {
		log.Fatal(err)
	}

	minioClient, err := mc.InitMinioClient(cfg.MinioEndpoint, cfg.MinioAccessKeyID, cfg.MinioSecretAccessKey, cfg.MinioUseSSL)
	if err != nil {
		log.Fatal(err)
	}

	// initialize storage interface
	storage := memory.New(memory.Config{
		GCInterval: 1 * time.Second,
	})

	// setup repositories
	userRepo := repository.NewUserRepository(dbPool)
	messageRepo := repository.NewMessageRepository(dbPool)
	conversationRepo := repository.NewConversationRepository(dbPool)
	objectRepo := repository.NewObjectRepository(dbPool)

	// setup services
	messageService := service.NewMessageService(messageRepo, conversationRepo, objectRepo)
	hubService := service.NewHubService(conversationRepo, userRepo, messageService)
	userService := service.NewUserService(userRepo, objectRepo, hubService, cfg)
	conversationService := service.NewConversationService(conversationRepo, userRepo, messageRepo, objectRepo, hubService)
	ticketService := service.NewTicketService(storage)
	objectService := service.NewObjectService(objectRepo, messageRepo, conversationRepo, minioClient)

	// setup middleware
	app.Use(middleware.CORS(cfg.AllowedOrigins))
	app.Use(middleware.Compress())
	app.Use(middleware.Logger())

	// setup handlers
	userHandler := handler.NewUserHandler(userService, cfg.AccessTokenDuration, cfg.RefreshTokenDuration)
	conversationHandler := handler.NewConversationHandler(conversationService, hubService)
	messageHandler := handler.NewMessageHandler(messageService, hubService)
	wsHandler := handler.NewWSHandler(hubService, ticketService, cfg.PingInterval, cfg.PongDelay)
	objectHandler := handler.NewObjectHandler(objectService)

	// setup routers
	v1 := app.Group("/api/v1")
	router.RegisterUserRoutes(v1, userHandler, cfg)
	router.RegisterConversationRoutes(v1, conversationHandler, messageHandler, cfg)
	router.RegisterMessageRoutes(v1, messageHandler, cfg)
	router.RegisterWSRoutes(v1, wsHandler, ticketService, cfg)
	router.RegisterAuthRoutes(v1, userHandler, cfg)
	router.RegisterObjectRoutes(v1, objectHandler, cfg)

	// start hubservice
	go hubService.Run()

	// for default files that are not served by minio
	app.Get("/uploads/*", middleware.JWT(cfg), static.New(cfg.UploadDir, static.Config{
		Browse:          false,
		Compress:        true,
		MaxAge:          31536000,
		NotFoundHandler: notFoundHandler,
		ByteRange:       true,
	}))

	// app listen
	go func() {
		log.Printf("running on port %s\n", cfg.AppPort)

		if err := app.Listen(cfg.AppHost+cfg.AppPort, fiber.ListenConfig{
			ShutdownTimeout: 1 * time.Minute,
		}); err != nil {
			log.Fatalf("server error, %v", err)
		}
	}()

	// graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("shutting down server...")

	hubService.Stop()

	if err := app.ShutdownWithTimeout(cfg.PongDelay + 1*time.Second); err != nil {
		log.Fatalf("server shutdown failed, %v\n", err)
	}

	log.Println("server shutdown gracefully")
}

func notFoundHandler(c fiber.Ctx) error {
	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
		"error": "asset not found",
		"path":  c.Path(),
	})
}
