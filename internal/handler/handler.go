package handler

import (
	"encoding-worker/internal/model"
	"encoding-worker/internal/service"

	"github.com/gofiber/fiber/v2"
)

type Handler struct {
	encoder *service.EncoderService
	apiKey  string
}

func NewHandler(encoder *service.EncoderService, apiKey string) *Handler {
	return &Handler{
		encoder: encoder,
		apiKey:  apiKey,
	}
}

// AuthMiddleware API 키 인증 미들웨어
func (h *Handler) AuthMiddleware(c *fiber.Ctx) error {
	if h.apiKey == "" {
		return c.Next()
	}

	key := c.Get("X-API-Key")
	if key != h.apiKey {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "Invalid API key",
		})
	}
	return c.Next()
}

// HealthCheck 헬스 체크
func (h *Handler) HealthCheck(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status": "ok",
	})
}

// StartEncoding 인코딩 시작
func (h *Handler) StartEncoding(c *fiber.Ctx) error {
	var req model.EncodingRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body",
		})
	}

	// 필수 필드 검증
	if req.MediaFileId == 0 || req.SourceURL == "" || req.CallbackURL == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Missing required fields: mediaFileId, sourceUrl, callbackUrl",
		})
	}

	if err := h.encoder.StartEncoding(req); err != nil {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
		"message":     "Encoding started",
		"mediaFileId": req.MediaFileId,
	})
}

// GetStatus 인코딩 상태 조회
func (h *Handler) GetStatus(c *fiber.Ctx) error {
	mediaFileId, err := c.ParamsInt("mediaFileId")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid mediaFileId",
		})
	}

	job, err := h.encoder.GetStatus(int64(mediaFileId))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"mediaFileId": job.MediaFileId,
		"status":      job.Status,
		"progress":    job.Progress,
		"message":     job.Message,
	})
}

// CancelEncoding 인코딩 취소
func (h *Handler) CancelEncoding(c *fiber.Ctx) error {
	mediaFileId, err := c.ParamsInt("mediaFileId")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid mediaFileId",
		})
	}

	if err := h.encoder.CancelEncoding(int64(mediaFileId)); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"message":     "Encoding cancelled",
		"mediaFileId": mediaFileId,
	})
}
