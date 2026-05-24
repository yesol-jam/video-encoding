package main

import (
	"encoding-worker/internal/config"
	"encoding-worker/internal/handler"
	"encoding-worker/internal/service"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

func main() {
	// 설정 로드
	cfg := config.Load()

	// 임시 디렉토리 생성
	if err := os.MkdirAll(cfg.TempDir, 0755); err != nil {
		log.Fatalf("Failed to create temp directory: %v", err)
	}

	// 스토리지 서비스 초기화
	storage, err := service.NewStorageService(cfg)
	if err != nil {
		log.Fatalf("Failed to initialize storage service: %v", err)
	}

	// 인코더 서비스 초기화
	encoder := service.NewEncoderService(cfg, storage)

	// 시작 시 오래된 임시 파일 정리 (24시간 이상)
	log.Println("Cleaning up old temporary files...")
	if err := encoder.CleanupOldTempFiles(24 * time.Hour); err != nil {
		log.Printf("Warning: startup cleanup failed: %v", err)
	}

	// 주기적 cleanup 시작 (1시간마다, 24시간 이상 오래된 파일 정리)
	stopCleanup := encoder.StartPeriodicCleanup(1*time.Hour, 24*time.Hour)
	log.Println("Periodic temp file cleanup scheduled (every 1 hour, files older than 24 hours)")

	// 핸들러 초기화
	h := handler.NewHandler(encoder, cfg.ApiKey)

	// Fiber 앱 생성
	app := fiber.New(fiber.Config{
		AppName:      "iTraining Encoding Worker",
		ServerHeader: "Fiber",
	})

	// 미들웨어
	app.Use(recover.New())
	app.Use(logger.New())
	app.Use(cors.New())

	// 헬스 체크 (인증 없음)
	app.Get("/health", h.HealthCheck)

	// API 라우트 (인증 필요)
	api := app.Group("/", h.AuthMiddleware)
	api.Post("/encode", h.StartEncoding)
	api.Get("/status/media/:mediaFileId", h.GetStatus)
	api.Post("/cancel/media/:mediaFileId", h.CancelEncoding)

	// Graceful shutdown
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-c
		log.Println("Shutting down server...")

		// 주기적 cleanup 중지
		log.Println("Stopping periodic cleanup...")
		stopCleanup()

		// Graceful shutdown 시 모든 임시 파일 정리
		log.Println("Cleaning up all temporary files...")
		if err := encoder.CleanupAllTempFiles(); err != nil {
			log.Printf("Warning: shutdown cleanup failed: %v", err)
		}

		app.Shutdown()
	}()

	// 서버 시작
	log.Printf("Starting encoding worker on port %s", cfg.Port)
	if err := app.Listen(":" + cfg.Port); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
