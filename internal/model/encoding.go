package model

import "time"

// EncodingStatus 인코딩 상태
type EncodingStatus string

const (
	StatusPending    EncodingStatus = "PENDING"
	StatusProcessing EncodingStatus = "PROCESSING"
	StatusCompleted  EncodingStatus = "COMPLETED"
	StatusFailed     EncodingStatus = "FAILED"
	StatusCancelled  EncodingStatus = "CANCELLED"
)

// EncodingRequest 인코딩 요청
type EncodingRequest struct {
	MediaFileId int64  `json:"mediaFileId"`
	Cid         int64  `json:"cid"` // DRM 패키징에 사용될 CID
	SourceURL   string `json:"sourceUrl"`
	CallbackURL string `json:"callbackUrl"`
}

// EncodingJob 인코딩 작업
type EncodingJob struct {
	MediaFileId int64          `json:"mediaFileId"`
	Cid         int64          `json:"cid"` // DRM 패키징에 사용될 CID
	SourceURL   string         `json:"sourceUrl"`
	CallbackURL string         `json:"callbackUrl"`
	Status      EncodingStatus `json:"status"`
	Progress    int            `json:"progress"`
	Message     string         `json:"message"`
	DrmPath     string         `json:"drmPath"`
	StartedAt   time.Time      `json:"startedAt"`
	CompletedAt *time.Time     `json:"completedAt,omitempty"`
}

// EncodingCallback 인코딩 완료 콜백
type EncodingCallback struct {
	MediaFileId  int64  `json:"mediaFileId"`
	Success      bool   `json:"success"`
	DrmPath      string `json:"drmPath,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// 260223 doverunner encoding 방식으로 변경
// // Resolution 영상 해상도
// type Resolution struct {
// 	Name       string // 360p, 720p, 1080p
// 	Width      int
// 	Height     int
// 	Bitrate    string // 영상 비트레이트
// 	AudioRate  string // 오디오 비트레이트
// 	MaxRate    string
// 	BufSize    string
// }
//
// // 지원하는 해상도 목록
// var Resolutions = []Resolution{
// 	{Name: "360p", Width: 640, Height: 360, Bitrate: "800k", AudioRate: "96k", MaxRate: "856k", BufSize: "1200k"},
// 	{Name: "720p", Width: 1280, Height: 720, Bitrate: "2800k", AudioRate: "128k", MaxRate: "2996k", BufSize: "4200k"},
// 	{Name: "1080p", Width: 1920, Height: 1080, Bitrate: "5000k", AudioRate: "192k", MaxRate: "5350k", BufSize: "7500k"},
// }
