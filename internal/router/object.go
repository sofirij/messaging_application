package router

import (
	"app/internal/config"
	"app/internal/handler"
	"app/internal/middleware"

	"github.com/gofiber/fiber/v3"
)

func RegisterObjectRoutes(r fiber.Router, h *handler.ObjectHandler, cfg *config.Config) {
	r.Get("/objects/:id", middleware.JWT(cfg), h.Get)
	r.Post("/objects/:id", middleware.JWT(cfg), h.Upload)
	r.Post("/objects/:id/verify", middleware.JWT(cfg), h.Verify)
}
