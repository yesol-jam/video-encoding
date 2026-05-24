package service

import (
	"bytes"
	"encoding/json"
	"encoding-worker/internal/config"
	"encoding-worker/internal/model"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type EncoderService struct {
	cfg     *config.Config
	storage *StorageService
	jobs    map[int64]*model.EncodingJob
	mu      sync.RWMutex
	sem     chan struct{} // 동시 실행 제한용 세마포어
}

func NewEncoderService(cfg *config.Config, storage *StorageService) *EncoderService {
	return &EncoderService{
		cfg:     cfg,
		storage: storage,
		jobs:    make(map[int64]*model.EncodingJob),
		sem:     make(chan struct{}, cfg.MaxConcurrentJobs),
	}
}

// StartEncoding 인코딩 시작
func (e *EncoderService) StartEncoding(req model.EncodingRequest) error {
	e.mu.Lock()
	if job, exists := e.jobs[req.MediaFileId]; exists {
		if job.Status == model.StatusPending || job.Status == model.StatusProcessing {
			e.mu.Unlock()
			return fmt.Errorf("encoding already in progress for mediaFileId %d", req.MediaFileId)
		}
	}

	job := &model.EncodingJob{
		MediaFileId: req.MediaFileId,
		Cid:         req.Cid,
		SourceURL:   req.SourceURL,
		CallbackURL: req.CallbackURL,
		Status:      model.StatusPending,
		Progress:    0,
		StartedAt:   time.Now(),
	}
	e.jobs[req.MediaFileId] = job
	e.mu.Unlock()

	go e.processEncoding(job)

	return nil
}

// GetStatus 인코딩 상태 조회
func (e *EncoderService) GetStatus(mediaFileId int64) (*model.EncodingJob, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	job, exists := e.jobs[mediaFileId]
	if !exists {
		return nil, fmt.Errorf("job not found for mediaFileId %d", mediaFileId)
	}
	return job, nil
}

// CancelEncoding 인코딩 취소
func (e *EncoderService) CancelEncoding(mediaFileId int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	job, exists := e.jobs[mediaFileId]
	if !exists {
		return fmt.Errorf("job not found for mediaFileId %d", mediaFileId)
	}

	if job.Status == model.StatusProcessing || job.Status == model.StatusPending {
		job.Status = model.StatusCancelled
		job.Message = "Cancelled by user"
		return nil
	}

	return fmt.Errorf("cannot cancel job in status %s", job.Status)
}

// updateStatus 상태 업데이트
func (e *EncoderService) updateStatus(job *model.EncodingJob, status model.EncodingStatus, progress int, message string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	job.Status = status
	job.Progress = progress
	job.Message = message
}

// failJob 작업 실패 처리
func (e *EncoderService) failJob(job *model.EncodingJob, message string) {
	e.mu.Lock()
	now := time.Now()
	job.Status = model.StatusFailed
	job.Message = message
	job.CompletedAt = &now
	e.mu.Unlock()

	log.Printf("Encoding failed for mediaFileId %d: %s", job.MediaFileId, message)

	e.sendCallback(job.CallbackURL, model.EncodingCallback{
		MediaFileId:  job.MediaFileId,
		Success:      false,
		ErrorMessage: message,
	})
}

// completeJob 작업 완료 처리
func (e *EncoderService) completeJob(job *model.EncodingJob, drmPath string) {
	e.mu.Lock()
	now := time.Now()
	job.Status = model.StatusCompleted
	job.Progress = 100
	job.Message = "Encoding completed successfully"
	job.DrmPath = drmPath
	job.CompletedAt = &now
	e.mu.Unlock()

	log.Printf("Encoding completed for mediaFileId %d: %s", job.MediaFileId, drmPath)

	e.sendCallback(job.CallbackURL, model.EncodingCallback{
		MediaFileId: job.MediaFileId,
		Success:     true,
		DrmPath:     drmPath,
	})
}

// sendCallback 콜백 전송
func (e *EncoderService) sendCallback(url string, callback model.EncodingCallback) {
	body, err := json.Marshal(callback)
	if err != nil {
		log.Printf("Failed to marshal callback: %v", err)
		return
	}

	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		log.Printf("Failed to create callback request: %v", err)
		return
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Callback-Secret", e.cfg.CallbackSecret)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Failed to send callback: %v", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("Callback returned status %d", resp.StatusCode)
	} else {
		log.Printf("Callback sent successfully for mediaFileId %d", callback.MediaFileId)
	}
}

// extractKeyFromURL URL에서 스토리지 키 추출
func (e *EncoderService) extractKeyFromURL(url string) string {
	publicURL := e.cfg.R2PublicURL
	if strings.HasPrefix(url, publicURL) {
		key := strings.TrimPrefix(url, publicURL)
		key = strings.TrimPrefix(key, "/")
		return key
	}
	return url
}

// extractHashFromURL URL에서 파일명 해시 추출
func (e *EncoderService) extractHashFromURL(url string) string {
	parts := strings.Split(url, "/")
	if len(parts) == 0 {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	filename := parts[len(parts)-1]
	if idx := strings.LastIndex(filename, "."); idx > 0 {
		return filename[:idx]
	}
	return filename
}

// CleanupOldTempFiles 오래된 임시 파일 정리
func (e *EncoderService) CleanupOldTempFiles(maxAge time.Duration) error {
	entries, err := os.ReadDir(e.cfg.TempDir)
	if err != nil {
		return fmt.Errorf("failed to read temp dir: %w", err)
	}

	now := time.Now()
	cleanedCount := 0
	var cleanupErrors []string

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		fullPath := filepath.Join(e.cfg.TempDir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			log.Printf("Failed to get info for %s: %v", fullPath, err)
			continue
		}

		if now.Sub(info.ModTime()) > maxAge {
			if err := os.RemoveAll(fullPath); err != nil {
				cleanupErrors = append(cleanupErrors, fmt.Sprintf("%s: %v", entry.Name(), err))
			} else {
				cleanedCount++
				log.Printf("Cleaned up old temp directory: %s (age: %v)", entry.Name(), now.Sub(info.ModTime()))
			}
		}
	}

	if cleanedCount > 0 {
		log.Printf("Cleaned up %d old temp directories", cleanedCount)
	}

	if len(cleanupErrors) > 0 {
		return fmt.Errorf("cleanup errors: %v", strings.Join(cleanupErrors, "; "))
	}

	return nil
}

// CleanupAllTempFiles 모든 임시 파일 정리 (shutdown 시)
func (e *EncoderService) CleanupAllTempFiles() error {
	entries, err := os.ReadDir(e.cfg.TempDir)
	if err != nil {
		return fmt.Errorf("failed to read temp dir: %w", err)
	}

	cleanedCount := 0
	var cleanupErrors []string

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		fullPath := filepath.Join(e.cfg.TempDir, entry.Name())
		if err := os.RemoveAll(fullPath); err != nil {
			cleanupErrors = append(cleanupErrors, fmt.Sprintf("%s: %v", entry.Name(), err))
		} else {
			cleanedCount++
		}
	}

	if cleanedCount > 0 {
		log.Printf("Cleaned up all %d temp directories during shutdown", cleanedCount)
	}

	if len(cleanupErrors) > 0 {
		return fmt.Errorf("cleanup errors: %v", strings.Join(cleanupErrors, "; "))
	}

	return nil
}

// StartPeriodicCleanup 주기적 cleanup 시작
func (e *EncoderService) StartPeriodicCleanup(interval time.Duration, maxAge time.Duration) func() {
	ticker := time.NewTicker(interval)
	done := make(chan bool)

	go func() {
		for {
			select {
			case <-ticker.C:
				log.Println("Starting periodic temp file cleanup...")
				if err := e.CleanupOldTempFiles(maxAge); err != nil {
					log.Printf("Periodic cleanup error: %v", err)
				}
			case <-done:
				ticker.Stop()
				log.Println("Periodic cleanup stopped")
				return
			}
		}
	}()

	return func() {
		close(done)
	}
}
