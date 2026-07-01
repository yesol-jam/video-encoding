# Video Encoding Worker

DRM이 적용된 DASH 스트리밍 영상을 자동으로 생성하는 Go 기반 인코딩 마이크로서비스입니다.

![Video Encoding Worker](image/6.png)

> **개발 기간**: 2024.07 – 2024.09  
> **역할**: 백엔드 단독 설계 및 구현  
> **기술 스택**: Go, Fiber, AWS SDK v2, Cloudflare R2, Docker

---

## 프로젝트 배경

이러닝 플랫폼에서 강의 영상을 서비스할 때 두 가지 핵심 요구사항이 있었습니다.

1. **불법 다운로드 방지**: 영상에 DRM을 적용하여 콘텐츠를 보호해야 했습니다.
2. **적응형 스트리밍**: 네트워크 상태에 따라 화질이 자동 조절되는 DASH 포맷이 필요했습니다.

기존에는 FFmpeg 기반 HLS 인코딩을 사용했으나, Widevine·PlayReady·FairPlay를 모두 지원하는 멀티 DRM 요구사항을 충족하기 위해 **doverunner-drm-packager** 기반의 DASH 인코딩 서버로 전면 재설계했습니다.

---

## 시스템 개요

```
백엔드 API
    │
    ├── POST /encode          원본 영상 URL + 콜백 URL 전달
    │
    ▼
Encoding Worker (this)
    │
    ├── 1. Cloudflare R2에서 원본 영상 다운로드
    ├── 2. doverunner-drm-packager 실행 → DASH+DRM 패키징
    ├── 3. 결과물(.mpd, .m4s, .m4a) R2 업로드
    └── 4. 완료 콜백 전송 → 백엔드가 스트리밍 URL 활성화
```

백엔드와 완전히 분리된 마이크로서비스로, 인코딩 요청을 받으면 비동기로 처리하고 완료 시 콜백으로 결과를 반환합니다.

---

## 핵심 구현

### 비동기 작업 처리

인코딩은 수 분이 소요될 수 있어 요청 즉시 `202 Accepted`를 반환하고 Goroutine으로 처리합니다. 클라이언트는 `/status` 폴링 또는 완료 콜백으로 결과를 수신합니다.

```go
// 요청 수신 즉시 응답 후 비동기 처리
go e.processEncoding(job)
return c.Status(202).JSON(fiber.Map{"message": "Encoding started", "mediaFileId": req.MediaFileId})
```

### 동시성 제어 (세마포어 패턴)

무제한 인코딩 동시 실행은 서버 리소스를 고갈시킵니다. 채널 기반 세마포어로 최대 동시 작업 수를 제어했습니다.

```go
sem := make(chan struct{}, cfg.MaxConcurrentJobs) // 기본값: 2

// 작업 시작 전 슬롯 획득, 완료 후 반납
e.sem <- struct{}{}
defer func() { <-e.sem }()
```

### 인코딩 진행률 단계 추적

단순 상태(시작/완료)가 아닌 세분화된 진행률을 제공하여 프론트엔드에서 진행 바를 표시할 수 있게 했습니다.

| 진행률 | 단계 |
|--------|------|
| 5% | 원본 파일 확인 |
| 10% | R2에서 원본 다운로드 |
| 20% | DRM 패키징 실행 |
| 80% | 결과물 R2 업로드 |
| 100% | 완료 + 콜백 전송 |

### 취소 처리

진행 중인 인코딩도 취소 요청을 받으면 각 단계 사이에서 상태를 확인하여 안전하게 중단합니다.

```go
// 각 주요 단계 후 취소 여부 확인
if job.Status == model.StatusCancelled {
    return
}
```

### Graceful Shutdown

서버 종료 시 진행 중인 작업을 갑자기 끊지 않고, 임시 파일을 정리하고 종료합니다.

```go
// SIGTERM 수신 시
encoder.CleanupAllTempFiles()
app.Shutdown()
```

### 임시 파일 자동 정리

인코딩 중 생성되는 `/tmp/encoding/` 내 파일들을 주기적으로 정리합니다.

- 서버 시작 시: 24시간 초과 잔여 파일 즉시 정리
- 1시간 주기: 24시간 초과 파일 자동 삭제
- 서버 종료 시: 전체 임시 파일 완전 정리

---

## API

**인증**: 모든 엔드포인트(헬스 체크 제외)에 `X-API-Key` 헤더 필요  
**포트**: 3001

| Method | Endpoint | 설명 |
|--------|----------|------|
| `GET` | `/health` | 서비스 상태 확인 |
| `POST` | `/encode` | 인코딩 작업 시작 |
| `GET` | `/status/media/:id` | 진행 상태 및 진행률 조회 |
| `POST` | `/cancel/media/:id` | 진행 중 인코딩 취소 |

**인코딩 요청**
```json
POST /encode
{
  "mediaFileId": 123,
  "cid": 456,
  "sourceUrl": "https://cdn.example.com/uploads/video/temp/source.mp4",
  "callbackUrl": "https://api.example.com/api/v1/stream/callback"
}
```

**완료 콜백** (인코딩 완료 시 callbackUrl로 자동 전송)
```json
{
  "mediaFileId": 123,
  "success": true,
  "drmPath": "uploads/video/abc123/manifest.mpd"
}
```

**상태 응답**
```json
{
  "mediaFileId": 123,
  "status": "PROCESSING",
  "progress": 45,
  "message": "Uploading to storage..."
}
```

---

## 프로젝트 구조

```
video-encoding/
├── cmd/
│   └── worker/
│       └── main.go              # 서버 초기화, 라우팅, Graceful Shutdown
├── internal/
│   ├── config/
│   │   └── config.go            # 환경변수 로드 및 Config 구조체
│   ├── handler/
│   │   └── handler.go           # REST API 핸들러, 인증 미들웨어
│   ├── model/
│   │   └── encoding.go          # 요청/응답/작업 상태 데이터 모델
│   └── service/
│       ├── encoder.go           # 인코딩 오케스트레이션, 작업 상태 관리
│       ├── drmPackager.go       # doverunner CLI 호출, 출력 파일 탐색
│       └── storage.go           # Cloudflare R2 연동 (업로드/다운로드/삭제)
├── go.mod
└── go.sum
```

---

## 기술적 의사결정

**왜 Go인가?**  
인코딩 자체는 외부 바이너리(doverunner)가 담당하므로 워커의 역할은 I/O 조율입니다. Go의 Goroutine과 채널은 다수의 동시 인코딩 작업을 가볍게 처리하는 데 적합했습니다.

**왜 Fiber인가?**  
net/http 표준 라이브러리 대비 Express.js 스타일의 직관적인 라우팅과 미들웨어 체인을 제공하며, 벤치마크상 높은 처리 성능을 보입니다.

**왜 메모리 기반 상태 저장인가?**  
인코딩 작업은 수 분 이내에 완료되고, 완료 즉시 콜백으로 결과를 전달합니다. 서비스 재시작 간격이 짧지 않은 운영 환경에서 Redis 등의 추가 인프라 없이 단순하게 유지하는 것이 이 규모에선 적합했습니다.

---

## Tech Stack

| 분류 | 기술 |
|------|------|
| Language | Go 1.21 |
| HTTP Framework | Fiber v2 |
| Cloud Storage | Cloudflare R2 (AWS SDK v2) |
| DRM Packager | doverunner-drm-packager (Widevine, PlayReady, FairPlay) |
| Containerization | Docker (Multi-stage build) |
