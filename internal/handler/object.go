package handler

import (
	"app/internal/model/request"
	"app/internal/model/response"
	"app/internal/service"
	"strconv"

	"github.com/gofiber/fiber/v3"
)

type ObjectHandler struct {
	objectService service.ObjectService
}

func NewObjectHandler(objectService service.ObjectService) *ObjectHandler {
	return &ObjectHandler{
		objectService: objectService,
	}
}

// Get redirects to the actual resource
func (o *ObjectHandler) Get(c fiber.Ctx) error {
	object := c.Params("id", "")
	objectID, err := strconv.Atoi(object)

	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(response.ErrorResponse{
			Error: response.ErrorDetail{
				Message: "invalid object id",
			},
		})
	}

	userID := c.Locals("user_id").(int)

	presignedURL, err := o.objectService.Get(c.Context(), userID, objectID)
	if err != nil {
		return HandleServiceError(c, err)
	}

	return c.Redirect().Status(fiber.StatusFound).To(*presignedURL)
}

func (o *ObjectHandler) Upload(c fiber.Ctx) error {
	var req request.Upload
	err := c.Bind().Body(&req)

	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(response.ErrorResponse{
			Error: response.ErrorDetail{
				Message: "bad request",
			},
		})
	}

	userID := c.Locals("user_id").(int)

	resp, err := o.objectService.Upload(c.Context(), userID, req)
	if err != nil {
		return HandleServiceError(c, err)
	}

	return c.JSON(response.Response[*response.ObjectUploadResponse]{
		Data: resp,
	})
}

func (o *ObjectHandler) Verify(c fiber.Ctx) error {
	object := c.Params("id", "")
	objectID, err := strconv.Atoi(object)

	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(response.ErrorResponse{
			Error: response.ErrorDetail{
				Message: "invalid object id",
			},
		})
	}

	userID := c.Locals("user_id").(int)

	err = o.objectService.Verify(c.Context(), userID, objectID)
	if err != nil {
		return HandleServiceError(c, err)
	}

	return c.SendStatus(fiber.StatusNoContent)
}
