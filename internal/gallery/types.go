package gallery

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

type MediaType string

const (
	MediaTypePhoto MediaType = "photo"
	MediaTypeVideo MediaType = "video"
)

type ThumbStatus string

const (
	ThumbStatusPending ThumbStatus = "pending"
	ThumbStatusReady   ThumbStatus = "ready"
	ThumbStatusFailed  ThumbStatus = "failed"
	ThumbStatusSkipped ThumbStatus = "skipped"
)

type MediaItem struct {
	FileID          uuid.UUID   `json:"fileId"`
	Name            string      `json:"name"`
	MIMEType        string      `json:"mimeType"`
	Size            int64       `json:"size"`
	MediaType       MediaType   `json:"mediaType"`
	TakenAt         time.Time   `json:"takenAt"`
	ModTime         time.Time   `json:"modTime"`
	Width           *int        `json:"width,omitempty"`
	Height          *int        `json:"height,omitempty"`
	DurationMs      *int        `json:"durationMs,omitempty"`
	CameraMake      *string     `json:"cameraMake,omitempty"`
	CameraModel     *string     `json:"cameraModel,omitempty"`
	Latitude        *float64    `json:"latitude,omitempty"`
	Longitude       *float64    `json:"longitude,omitempty"`
	LocationCity    *string     `json:"locationCity,omitempty"`
	LocationRegion  *string     `json:"locationRegion,omitempty"`
	LocationCountry *string     `json:"locationCountry,omitempty"`
	Archived        bool        `json:"archived"`
	Bookmarked      bool        `json:"bookmarked"`
	ThumbStatus     ThumbStatus `json:"thumbStatus"`
	Generation      int64       `json:"generation"`
}

type TimelineQuery struct {
	Cursor     string
	Limit      int
	MediaType  string // "", "all", "photo", "video"
	Bookmarked bool
	Archived   bool
	Bucket     string // optional "YYYY-MM"
	Place      string // optional location_city filter
	Camera     string // optional camera_model filter
	AlbumID    *uuid.UUID
	Search     string
}

type TimelineResponse struct {
	Items      []MediaItem `json:"items"`
	NextCursor string      `json:"nextCursor,omitempty"`
}

type TimeBucket struct {
	Bucket string `json:"bucket"` // YYYY-MM
	Year   int    `json:"year"`
	Month  int    `json:"month"`
	Count  int64  `json:"count"`
}

type GalleryStats struct {
	TotalPhotos  int64 `json:"totalPhotos"`
	TotalVideos  int64 `json:"totalVideos"`
	TotalAlbums  int64 `json:"totalAlbums"`
	PendingIndex int64 `json:"pendingIndex"`
	FFmpegReady  bool  `json:"ffmpegReady"`
}

type Album struct {
	ID          uuid.UUID  `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	CoverFileID *uuid.UUID `json:"coverFileId,omitempty"`
	CoverName   string     `json:"coverName,omitempty"`
	CoverType   MediaType  `json:"coverType,omitempty"`
	ItemCount   int64      `json:"itemCount"`
	EarliestAt  *time.Time `json:"earliestAt,omitempty"`
	LatestAt    *time.Time `json:"latestAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

type TelegramDialog struct {
	ChatID        int64  `json:"chatId"`
	ChatType      string `json:"chatType"` // "chat" | "supergroup" | "channel" | "saved"
	Title         string `json:"title"`
	Username      string `json:"username,omitempty"`
	ImportedCount int64  `json:"importedCount"`
}

type ImportRequest struct {
	ChatID        int64  `json:"chatId"`
	ChatType      string `json:"chatType"`
	FolderName    string `json:"folderName,omitempty"`
	AlbumTitle    string `json:"albumTitle,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	IncludePhotos *bool  `json:"includePhotos,omitempty"`
	IncludeVideos *bool  `json:"includeVideos,omitempty"`
}

type ImportStatus struct {
	JobID      string     `json:"jobId,omitempty"`
	ChatID     int64      `json:"chatId,omitempty"`
	ChatType   string     `json:"chatType,omitempty"`
	ChatTitle  string     `json:"chatTitle,omitempty"`
	Status     string     `json:"status"` // "idle" | "running" | "completed" | "cancelled" | "failed"
	Scanned    int        `json:"scanned"`
	Imported   int        `json:"imported"`
	Skipped    int        `json:"skipped"`
	Failed     int        `json:"failed"`
	LastError  string     `json:"lastError,omitempty"`
	AlbumID    *uuid.UUID `json:"albumId,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// ClassifyMedia detects whether a file is a supported gallery photo or video.
func ClassifyMedia(mimeType, name string) (MediaType, bool) {
	mime := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	if strings.HasPrefix(mime, "image/") && mime != "image/svg+xml" {
		return MediaTypePhoto, true
	}
	if strings.HasPrefix(mime, "video/") {
		return MediaTypeVideo, true
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".heic", ".heif", ".avif", ".bmp":
		return MediaTypePhoto, true
	case ".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".3gp", ".ts", ".mts":
		return MediaTypeVideo, true
	default:
		return "", false
	}
}
