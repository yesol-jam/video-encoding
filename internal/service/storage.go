package service

import (
	"context"
	"encoding-worker/internal/config"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type StorageService struct {
	client     *s3.Client
	bucketName string
	publicURL  string
}

func NewStorageService(cfg *config.Config) (*StorageService, error) {
	// R2 커스텀 엔드포인트 설정
	customResolver := aws.EndpointResolverWithOptionsFunc(
		func(service, region string, options ...interface{}) (aws.Endpoint, error) {
			return aws.Endpoint{
				URL: cfg.R2Endpoint,
			}, nil
		},
	)

	// AWS SDK 설정
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithEndpointResolverWithOptions(customResolver),
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(
				cfg.R2AccessKeyID,
				cfg.R2SecretAccessKey,
				"",
			),
		),
		awsconfig.WithRegion("auto"),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	client := s3.NewFromConfig(awsCfg)

	return &StorageService{
		client:     client,
		bucketName: cfg.R2BucketName,
		publicURL:  cfg.R2PublicURL,
	}, nil
}

// DownloadFile R2에서 파일 다운로드
func (s *StorageService) DownloadFile(ctx context.Context, key string, destPath string) error {
	result, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucketName),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("failed to download from R2: %w", err)
	}
	defer result.Body.Close()

	// 디렉토리 생성
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	// 파일 생성
	file, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer file.Close()

	// 복사
	if _, err := io.Copy(file, result.Body); err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}

	return nil
}

// UploadFile R2에 파일 업로드
func (s *StorageService) UploadFile(ctx context.Context, localPath string, key string, contentType string) error {
	file, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucketName),
		Key:         aws.String(key),
		Body:        file,
		ContentType: aws.String(contentType),
	})
	if err != nil {
		return fmt.Errorf("failed to upload to R2: %w", err)
	}

	return nil
}

// UploadDirectory 디렉토리 내 모든 파일 업로드
func (s *StorageService) UploadDirectory(ctx context.Context, localDir string, remotePrefix string) error {
	return filepath.Walk(localDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}

		// 상대 경로 계산
		relPath, err := filepath.Rel(localDir, path)
		if err != nil {
			return err
		}

		// 원격 키 생성 (Windows 백슬래시를 슬래시로 변환)
		remoteKey := strings.ReplaceAll(filepath.Join(remotePrefix, relPath), "\\", "/")

		// Content-Type 결정
		contentType := "application/octet-stream"
		ext := filepath.Ext(path)
		switch ext {
		case ".m3u8":
			contentType = "application/vnd.apple.mpegurl"
		case ".ts":
			contentType = "video/mp2t"
		case ".key":
			contentType = "application/octet-stream"
		// DASH content types
		case ".mpd":
			contentType = "application/dash+xml"
		case ".m4s":
			contentType = "video/iso.segment"
		case ".m4a":
			contentType = "audio/mp4"
		case ".m4v", ".mp4":
			contentType = "video/mp4"
		}

		return s.UploadFile(ctx, path, remoteKey, contentType)
	})
}

// DeleteFile R2에서 파일 삭제
func (s *StorageService) DeleteFile(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucketName),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("failed to delete from R2: %w", err)
	}
	return nil
}

// GetPublicURL 공개 URL 반환
func (s *StorageService) GetPublicURL(key string) string {
	return fmt.Sprintf("%s/%s", s.publicURL, key)
}
