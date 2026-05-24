package config

import (
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	// Server
	Port           string
	ApiKey         string
	CallbackSecret string
	TempDir        string

	// R2 Storage
	R2AccountID       string
	R2AccessKeyID     string
	R2SecretAccessKey string
	R2BucketName      string
	R2Endpoint        string
	R2PublicURL       string

	// FFmpeg
	FFmpegPath  string
	FFprobePath string

	// Doverunner DRM Packager
	DoverunnerPath     string
	DoverunnerEncToken string

	// Encoding
	MaxConcurrentJobs int
}

func Load() *Config {
	// .env 파일 자동 로드 (파일이 없어도 에러를 무시)
	// .env.local을 먼저 시도하고, 없으면 .env 사용
	if err := godotenv.Load(".env.local"); err != nil {
		if err := godotenv.Load(); err != nil {
			log.Println("No .env file found, using environment variables")
		}
	}

	return &Config{
		Port:           getEnv("ENCODING_SERVER_PORT", "3001"),
		ApiKey:         getEnv("ENCODING_API_KEY", ""),
		CallbackSecret: getEnv("CALLBACK_SECRET", "callback-secret-change-in-production"),
		TempDir:        getEnv("ENCODING_TEMP_DIR", "/tmp/encoding"),

		R2AccountID:       getEnv("R2_ACCOUNT_ID", ""),
		R2AccessKeyID:     getEnv("R2_ACCESS_KEY_ID", ""),
		R2SecretAccessKey: getEnv("R2_SECRET_ACCESS_KEY", ""),
		R2BucketName:      getEnv("R2_BUCKET_NAME", "itraining"),
		R2Endpoint:        getEnv("R2_ENDPOINT", ""),
		R2PublicURL:       getEnv("R2_PUBLIC_URL", ""),

		FFmpegPath:  getEnv("FFMPEG_PATH", "ffmpeg"),
		FFprobePath: getEnv("FFPROBE_PATH", "ffprobe"),

		DoverunnerPath:     getEnv("DOVERUNNER_PATH", "./doverunner-drm-packager"),
		DoverunnerEncToken: getEnv("DOVERUNNER_ENC_TOKEN", ""),

		MaxConcurrentJobs: getEnvInt("MAX_CONCURRENT_JOBS", 2),
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.Atoi(value); err == nil {
			return intVal
		}
	}
	return defaultValue
}
