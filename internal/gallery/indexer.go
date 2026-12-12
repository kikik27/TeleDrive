package gallery

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/tgdrive/teldrive/v2/internal/transfer"
)

const (
	photoHeaderReadLimit = 256 << 10 // 256 KiB is enough for EXIF + dimensions
	videoThumbMaxWidth   = 480
	videoThumbTimeout    = 45 * time.Second
)

// Indexer extracts EXIF photo metadata and generates FFmpeg video poster
// thumbnails in the background with strict concurrency=1 so a 2 GB RAM / 2 vCPU
// VPS never spikes memory or gets OOM-killed.
type Indexer struct {
	store      *Store
	downloader *transfer.Downloader
	geocoder   *ReverseGeocoder
	thumbDir   string
	ffmpegBin  string
	ffprobeBin string
	logger     *slog.Logger

	trigger chan struct{}
	sem     chan struct{} // strict 1-at-a-time worker semaphore
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	mu      sync.Mutex
	started bool
}

func NewIndexer(store *Store, downloader *transfer.Downloader, thumbDir string, logger *slog.Logger) (*Indexer, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if thumbDir != "" {
		if err := os.MkdirAll(thumbDir, 0o750); err != nil {
			return nil, fmt.Errorf("create video thumbnail directory: %w", err)
		}
	}
	ffmpegBin, _ := exec.LookPath("ffmpeg")
	ffprobeBin, _ := exec.LookPath("ffprobe")
	return &Indexer{
		store:      store,
		downloader: downloader,
		geocoder:   NewReverseGeocoder(),
		thumbDir:   thumbDir,
		ffmpegBin:  ffmpegBin,
		ffprobeBin: ffprobeBin,
		logger:     logger,
		trigger:    make(chan struct{}, 1),
		sem:        make(chan struct{}, 1),
	}, nil
}

func (idx *Indexer) FFmpegAvailable() bool {
	return idx != nil && idx.ffmpegBin != ""
}

func (idx *Indexer) VideoThumbPath(userID int64, fileID uuid.UUID) string {
	if idx.thumbDir == "" {
		return ""
	}
	return filepath.Join(idx.thumbDir, fmt.Sprintf("%d_%s.webp", userID, fileID.String()))
}

func (idx *Indexer) Start(ctx context.Context) {
	idx.mu.Lock()
	if idx.started {
		idx.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	idx.cancel = cancel
	idx.started = true
	idx.mu.Unlock()

	idx.wg.Add(1)
	go func() {
		defer idx.wg.Done()
		idx.loop(runCtx)
	}()
	idx.Trigger()
}

func (idx *Indexer) Stop() {
	idx.mu.Lock()
	if !idx.started {
		idx.mu.Unlock()
		return
	}
	cancel := idx.cancel
	idx.started = false
	idx.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	idx.wg.Wait()
}

func (idx *Indexer) Trigger() {
	if idx == nil {
		return
	}
	select {
	case idx.trigger <- struct{}{}:
	default:
	}
}

func (idx *Indexer) loop(ctx context.Context) {
	ticker := time.NewTicker(45 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-idx.trigger:
			idx.drain(ctx)
		case <-ticker.C:
			idx.drain(ctx)
		}
	}
}

func (idx *Indexer) drain(ctx context.Context) {
	if idx.store == nil || idx.downloader == nil {
		return
	}
	// Discover any active photo/video files uploaded via standard Teldrive endpoints.
	if _, err := idx.store.SeedMissingMetadata(ctx, 0, 200); err != nil && !errors.Is(err, context.Canceled) {
		idx.logger.Warn("gallery.seed_metadata_failed", "error", err)
	}

	for {
		if ctx.Err() != nil {
			return
		}
		batch, err := idx.store.NextPendingMedia(ctx, 10)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				idx.logger.Warn("gallery.poll_pending_failed", "error", err)
			}
			return
		}
		if len(batch) == 0 {
			return
		}
		for _, job := range batch {
			if ctx.Err() != nil {
				return
			}
			idx.processOne(ctx, job)
		}
	}
}

func (idx *Indexer) processOne(ctx context.Context, job PendingMediaJob) {
	select {
	case idx.sem <- struct{}{}:
		defer func() { <-idx.sem }()
	case <-ctx.Done():
		return
	}

	switch job.MediaType {
	case MediaTypePhoto:
		idx.indexPhoto(ctx, job)
	case MediaTypeVideo:
		idx.indexVideo(ctx, job)
	}
}

func (idx *Indexer) indexPhoto(ctx context.Context, job PendingMediaJob) {
	jobCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	readLen := min(job.Size, int64(photoHeaderReadLimit))
	if readLen <= 0 {
		readLen = photoHeaderReadLimit
	}
	dl, err := idx.downloader.Open(jobCtx, transfer.DownloadRequest{
		UserID: job.UserID,
		FileID: job.FileID,
		Offset: 0,
		Length: readLen,
	})
	if err != nil {
		errMsg := err.Error()
		_ = idx.store.UpsertMetadata(ctx, MetadataUpdate{
			FileID:      job.FileID,
			UserID:      job.UserID,
			MediaType:   MediaTypePhoto,
			ThumbStatus: ThumbStatusFailed,
			ThumbError:  &errMsg,
		})
		return
	}
	defer dl.Reader.Close()

	header, err := ReadBoundedHeader(dl.Reader, photoHeaderReadLimit)
	if err != nil && len(header) == 0 {
		errMsg := err.Error()
		_ = idx.store.UpsertMetadata(ctx, MetadataUpdate{
			FileID:      job.FileID,
			UserID:      job.UserID,
			MediaType:   MediaTypePhoto,
			ThumbStatus: ThumbStatusFailed,
			ThumbError:  &errMsg,
		})
		return
	}

	meta := ExtractPhotoMetadata(header)
	update := MetadataUpdate{
		FileID:      job.FileID,
		UserID:      job.UserID,
		MediaType:   MediaTypePhoto,
		TakenAt:     meta.TakenAt,
		ThumbStatus: ThumbStatusReady,
	}
	if meta.Width > 0 {
		w := meta.Width
		update.Width = &w
	}
	if meta.Height > 0 {
		h := meta.Height
		update.Height = &h
	}
	if meta.CameraMake != "" {
		makeStr := meta.CameraMake
		update.CameraMake = &makeStr
	}
	if meta.CameraModel != "" {
		modelStr := meta.CameraModel
		update.CameraModel = &modelStr
	}
	if meta.Latitude != nil && meta.Longitude != nil {
		update.Latitude = meta.Latitude
		update.Longitude = meta.Longitude
		if place, ok := idx.geocoder.Lookup(jobCtx, *meta.Latitude, *meta.Longitude); ok {
			if place.City != "" {
				c := place.City
				update.LocationCity = &c
			}
			if place.Region != "" {
				r := place.Region
				update.LocationRegion = &r
			}
			if place.Country != "" {
				co := place.Country
				update.LocationCountry = &co
			}
		}
	}
	if err := idx.store.UpsertMetadata(ctx, update); err != nil {
		idx.logger.Warn("gallery.upsert_photo_metadata_failed", "file_id", job.FileID, "error", err)
	}
}

// indexVideo uses an ephemeral 127.0.0.1 HTTP Range proxy so ffmpeg/ffprobe
// only downloads the tiny byte ranges needed for moov metadata and 1 poster
// frame (typically 1-4 MB even for a 1.5 GB video) — ideal for a 2 GB RAM VPS.
func (idx *Indexer) indexVideo(ctx context.Context, job PendingMediaJob) {
	if !idx.FFmpegAvailable() || idx.thumbDir == "" {
		_ = idx.store.UpsertMetadata(ctx, MetadataUpdate{
			FileID:      job.FileID,
			UserID:      job.UserID,
			MediaType:   MediaTypeVideo,
			ThumbStatus: ThumbStatusSkipped,
		})
		return
	}

	jobCtx, cancel := context.WithTimeout(ctx, videoThumbTimeout)
	defer cancel()

	streamURL, shutdown, err := idx.startLoopbackRangeProxy(jobCtx, job)
	if err != nil {
		errMsg := err.Error()
		_ = idx.store.UpsertMetadata(ctx, MetadataUpdate{
			FileID:      job.FileID,
			UserID:      job.UserID,
			MediaType:   MediaTypeVideo,
			ThumbStatus: ThumbStatusFailed,
			ThumbError:  &errMsg,
		})
		return
	}
	defer shutdown()

	update := MetadataUpdate{
		FileID:      job.FileID,
		UserID:      job.UserID,
		MediaType:   MediaTypeVideo,
		ThumbStatus: ThumbStatusReady,
	}

	if idx.ffprobeBin != "" {
		if info, probeErr := idx.probeVideo(jobCtx, streamURL); probeErr == nil {
			if info.Width > 0 {
				w := info.Width
				update.Width = &w
			}
			if info.Height > 0 {
				h := info.Height
				update.Height = &h
			}
			if info.DurationMs > 0 {
				d := info.DurationMs
				update.DurationMs = &d
			}
			if info.CreationTime != nil {
				update.TakenAt = info.CreationTime
			}
			if info.Latitude != nil && info.Longitude != nil {
				update.Latitude = info.Latitude
				update.Longitude = info.Longitude
				if place, ok := idx.geocoder.Lookup(jobCtx, *info.Latitude, *info.Longitude); ok {
					if place.City != "" {
						c := place.City
						update.LocationCity = &c
					}
					if place.Region != "" {
						r := place.Region
						update.LocationRegion = &r
					}
					if place.Country != "" {
						co := place.Country
						update.LocationCountry = &co
					}
				}
			}
		}
	}

	outPath := idx.VideoThumbPath(job.UserID, job.FileID)
	// Skip re-encoding poster if a valid cached WebP already exists on disk (e.g. during GPS rescan).
	if st, statErr := os.Stat(outPath); statErr != nil || st.Size() == 0 {
		tmpPath := outPath + ".tmp"
		_ = os.Remove(tmpPath)

		// Try extracting frame at 1s first (skips black fade-in), fallback to 0s for ultra-short clips.
		if err := idx.extractVideoPoster(jobCtx, streamURL, "00:00:01", tmpPath); err != nil {
			if retryErr := idx.extractVideoPoster(jobCtx, streamURL, "00:00:00", tmpPath); retryErr != nil {
				_ = os.Remove(tmpPath)
				errMsg := retryErr.Error()
				update.ThumbStatus = ThumbStatusFailed
				update.ThumbError = &errMsg
				_ = idx.store.UpsertMetadata(ctx, update)
				return
			}
		}
		if err := os.Rename(tmpPath, outPath); err != nil {
			_ = os.Remove(tmpPath)
			errMsg := err.Error()
			update.ThumbStatus = ThumbStatusFailed
			update.ThumbError = &errMsg
		}
	}

	if err := idx.store.UpsertMetadata(ctx, update); err != nil {
		idx.logger.Warn("gallery.upsert_video_metadata_failed", "file_id", job.FileID, "error", err)
	}
}

func (idx *Indexer) extractVideoPoster(ctx context.Context, streamURL, seek, outPath string) error {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-threads", "1",
		"-ss", seek,
		"-i", streamURL,
		"-an", "-sn", "-dn",
		"-frames:v", "1",
		"-vf", fmt.Sprintf("scale='min(%d,iw)':-2", videoThumbMaxWidth),
		"-f", "webp",
		"-quality", "78",
		outPath,
	}
	cmd := exec.CommandContext(ctx, idx.ffmpegBin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	st, err := os.Stat(outPath)
	if err != nil || st.Size() == 0 {
		return errors.New("ffmpeg produced empty video thumbnail")
	}
	return nil
}

type ffprobeResult struct {
	Width        int
	Height       int
	DurationMs   int
	CreationTime *time.Time
	Latitude     *float64
	Longitude    *float64
}

func (idx *Indexer) probeVideo(ctx context.Context, streamURL string) (ffprobeResult, error) {
	cmd := exec.CommandContext(ctx, idx.ffprobeBin,
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"-select_streams", "v:0",
		streamURL,
	)
	out, err := cmd.Output()
	if err != nil {
		return ffprobeResult{}, err
	}
	var payload struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
			Tags   struct {
				Rotate string `json:"rotate"`
			} `json:"tags"`
			SideDataList []struct {
				Rotation int `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return ffprobeResult{}, err
	}
	var res ffprobeResult
	if len(payload.Streams) > 0 {
		s := payload.Streams[0]
		res.Width = s.Width
		res.Height = s.Height
		rot := 0
		if r, err := strconv.Atoi(strings.TrimSpace(s.Tags.Rotate)); err == nil {
			rot = r
		}
		for _, sd := range s.SideDataList {
			if sd.Rotation != 0 {
				rot = sd.Rotation
			}
		}
		if (rot == 90 || rot == -90 || rot == 270 || rot == -270) && res.Width > 0 && res.Height > 0 {
			res.Width, res.Height = res.Height, res.Width
		}
	}
	if sec, err := strconv.ParseFloat(strings.TrimSpace(payload.Format.Duration), 64); err == nil && sec > 0 {
		res.DurationMs = int(sec * 1000)
	}
	for k, v := range payload.Format.Tags {
		kl := strings.ToLower(strings.TrimSpace(k))
		if kl == "creation_time" {
			if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(v)); err == nil && parsed.Year() >= 1970 {
				utc := parsed.UTC()
				res.CreationTime = &utc
			}
		} else if kl == "location" || kl == "com.apple.quicktime.location.iso6709" {
			if lat, lon, ok := ParseISO6709Location(v); ok {
				res.Latitude = &lat
				res.Longitude = &lon
			}
		}
	}
	return res, nil
}

func (idx *Indexer) startLoopbackRangeProxy(ctx context.Context, job PendingMediaJob) (string, func(), error) {
	var tokenBytes [16]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return "", nil, err
	}
	token := hex.EncodeToString(tokenBytes[:])

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/"+token, func(w http.ResponseWriter, r *http.Request) {
		start := int64(0)
		end := job.Size - 1
		partial := false
		if hdr := strings.TrimSpace(r.Header.Get("Range")); strings.HasPrefix(hdr, "bytes=") {
			spec := strings.TrimPrefix(hdr, "bytes=")
			parts := strings.SplitN(spec, "-", 2)
			if len(parts) == 2 {
				if parts[0] != "" {
					if v, err := strconv.ParseInt(parts[0], 10, 64); err == nil && v >= 0 {
						start = v
					}
				}
				if parts[1] != "" {
					if v, err := strconv.ParseInt(parts[1], 10, 64); err == nil && v >= start && v < job.Size {
						end = v
					}
				}
				partial = true
			}
		}
		if start >= job.Size {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		length := end - start + 1
		dl, err := idx.downloader.Open(r.Context(), transfer.DownloadRequest{
			UserID: job.UserID,
			FileID: job.FileID,
			Offset: start,
			Length: length,
		})
		if err != nil {
			http.Error(w, "stream unavailable", http.StatusBadGateway)
			return
		}
		defer dl.Reader.Close()

		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Type", dl.ContentType)
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
		if partial {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, job.Size))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		_, _ = io.CopyN(w, dl.Reader, length)
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	shutdown := func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		_ = ln.Close()
	}
	return fmt.Sprintf("http://%s/%s", ln.Addr().String(), token), shutdown, nil
}
