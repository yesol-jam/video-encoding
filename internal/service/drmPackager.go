package service

import (
	"bytes"
	"context"
	"encoding-worker/internal/model"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// extractR2StorageKey CDN URL 또는 storageKey에서 R2 키 추출
// 입력 예시:
//   - "https://cdn.example.com/uploads/video/temp/abc.mp4" -> "uploads/video/temp/abc.mp4"
//   - "uploads/video/temp/abc.mp4" -> "uploads/video/temp/abc.mp4"
// 보안: path traversal 방지 (.. 포함 시 빈 문자열 반환)
func extractR2StorageKey(sourceURL string) string {
	// path traversal 공격 방지
	if strings.Contains(sourceURL, "..") {
		log.Printf("[SECURITY] Path traversal attempt detected: %s", sourceURL)
		return ""
	}

	// R2 temp 경로 패턴 찾기
	const tempPrefix = "uploads/video/temp/"
	idx := strings.Index(sourceURL, tempPrefix)
	if idx == -1 {
		return ""
	}

	return sourceURL[idx:]
}

// processEncoding doverunner-drm-packager를 사용한 인코딩 처리
func (e *EncoderService) processEncoding(job *model.EncodingJob) {
	e.sem <- struct{}{}
	defer func() { <-e.sem }()

	ctx := context.Background()

	// 1. 원본 파일 준비 (R2 또는 로컬)
	e.updateStatus(job, model.StatusProcessing, 5, "Checking source file...")

	var sourcePath string
	var downloadedFile string // R2에서 다운로드한 경우 정리할 파일 경로
	var r2StorageKey string   // R2 temp 파일인 경우 삭제용 키

	r2StorageKey = extractR2StorageKey(job.SourceURL)
	if r2StorageKey != "" {
		// R2 스토리지에서 다운로드
		log.Printf("Source is R2 temp file: url=%s, key=%s", job.SourceURL, r2StorageKey)

		tempDir, err := filepath.Abs(e.cfg.TempDir)
		if err != nil {
			e.failJob(job, fmt.Sprintf("failed to resolve temp dir: %v", err))
			return
		}

		// 다운로드할 로컬 경로 생성
		filename := filepath.Base(job.SourceURL)
		downloadDir := filepath.Join(tempDir, fmt.Sprintf("%d", job.MediaFileId), "source")
		if err := os.MkdirAll(downloadDir, 0755); err != nil {
			e.failJob(job, fmt.Sprintf("failed to create download dir: %v", err))
			return
		}

		downloadedFile = filepath.Join(downloadDir, filename)
		sourcePath = downloadedFile

		log.Printf("Downloading from R2: key=%s -> %s", r2StorageKey, downloadedFile)
		e.updateStatus(job, model.StatusProcessing, 10, "Downloading from storage...")

		if err := e.storage.DownloadFile(ctx, r2StorageKey, downloadedFile); err != nil {
			e.failJob(job, fmt.Sprintf("failed to download from R2: %v", err))
			return
		}

		log.Printf("R2 download completed: %s", downloadedFile)
	} else {
		// 로컬 파일 직접 사용
		sourcePath = job.SourceURL
		if _, err := os.Stat(sourcePath); err != nil {
			e.failJob(job, fmt.Sprintf("source file not found: %s", sourcePath))
			return
		}
	}

	log.Printf("Source file ready: %s", sourcePath)

	// 2. 출력 디렉토리 생성
	tempDir, err := filepath.Abs(e.cfg.TempDir)
	if err != nil {
		e.failJob(job, fmt.Sprintf("failed to resolve temp dir: %v", err))
		return
	}

	contentDir := filepath.Join(tempDir, fmt.Sprintf("%d", job.MediaFileId))
	outputDir := filepath.Join(contentDir, "output")

	if err := os.MkdirAll(outputDir, 0755); err != nil {
		e.failJob(job, fmt.Sprintf("failed to create output dir: %v", err))
		return
	}
	defer os.RemoveAll(contentDir)

	if job.Status == model.StatusCancelled {
		return
	}

	// 3. doverunner-drm-packager 실행
	e.updateStatus(job, model.StatusProcessing, 20, "Running DRM packaging...")

	cidStr := fmt.Sprintf("%d", job.Cid) // DRM CID 사용
	if err := e.runDoverunner(sourcePath, outputDir, cidStr); err != nil {
		e.failJob(job, fmt.Sprintf("doverunner packaging failed: %v", err))
		return
	}

	if job.Status == model.StatusCancelled {
		return
	}

	// 4. R2에 업로드
	e.updateStatus(job, model.StatusProcessing, 80, "Uploading to storage...")

	filename := filepath.Base(sourcePath)
	videoHash := strings.TrimSuffix(filename, filepath.Ext(filename))
	remotePrefix := fmt.Sprintf("uploads/video/%s", videoHash)
	if err := e.storage.UploadDirectory(ctx, outputDir, remotePrefix); err != nil {
		e.failJob(job, fmt.Sprintf("failed to upload to R2: %v", err))
		return
	}

	// 5. R2 temp 파일 삭제 (presigned 업로드 방식인 경우)
	if r2StorageKey != "" {
		if err := e.storage.DeleteFile(ctx, r2StorageKey); err != nil {
			// 삭제 실패는 warning만 로그하고 계속 진행 (인코딩 결과에 영향 없음)
			log.Printf("[WARN] Failed to delete R2 temp file: key=%s, err=%v", r2StorageKey, err)
		} else {
			log.Printf("R2 temp file deleted: %s", r2StorageKey)
		}
	}

	// 6. 완료
	mpdFile, err := e.findMPDFile(outputDir)
	if err != nil {
		e.failJob(job, fmt.Sprintf("failed to find .mpd manifest: %v", err))
		return
	}

	outputPath := fmt.Sprintf("%s/%s", remotePrefix, strings.ReplaceAll(mpdFile, "\\", "/"))
	e.completeJob(job, outputPath)
}

// runDoverunner doverunner-drm-packager CLI 실행
func (e *EncoderService) runDoverunner(inputPath, outputDir, contentID string) error {
	// doverunner 바이너리 절대경로 변환
	doverunnerPath, err := filepath.Abs(e.cfg.DoverunnerPath)
	if err != nil {
		return fmt.Errorf("failed to resolve doverunner path: %v", err)
	}

	args := []string{
		"--enc_token", e.cfg.DoverunnerEncToken,
		"--content_id", contentID,
		"--cmaf", // CMAF: Widevine + PlayReady + FairPlay 모두 지원
		"-i", inputPath,
		"-o", outputDir,
	}

	cmd := exec.Command(doverunnerPath, args...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	log.Printf("Running doverunner: %s %s", e.cfg.DoverunnerPath, strings.Join(args, " "))

	// 바이너리 존재 여부 및 권한 확인
	if info, err := os.Stat(doverunnerPath); err != nil {
		log.Printf("[DEBUG] doverunner binary NOT found at %s: %v", doverunnerPath, err)
	} else {
		log.Printf("[DEBUG] doverunner binary found: path=%s, size=%d, mode=%s", doverunnerPath, info.Size(), info.Mode())
	}

	if realPath, err := filepath.EvalSymlinks(doverunnerPath); err == nil && realPath != doverunnerPath {
		log.Printf("[DEBUG] doverunner is symlink -> %s", realPath)
	}

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("doverunner error: %v\nstdout: %s\nstderr: %s",
			err, stdout.String(), stderr.String())
	}

	log.Printf("Doverunner completed successfully for content %s. stdout: %s", contentID, stdout.String())
	return nil
}

// findMPDFile 출력 디렉토리에서 .mpd 매니페스트 파일 탐색
func (e *EncoderService) findMPDFile(outputDir string) (string, error) {
	var mpdFile string

	err := filepath.Walk(outputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(info.Name(), ".mpd") {
			relPath, _ := filepath.Rel(outputDir, path)
			mpdFile = relPath
			return filepath.SkipDir
		}
		return nil
	})

	if err != nil && mpdFile == "" {
		return "", fmt.Errorf("no .mpd file found in output directory")
	}
	if mpdFile == "" {
		return "", fmt.Errorf("no .mpd file found in output directory")
	}

	return mpdFile, nil
}
