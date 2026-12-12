package gallery

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/divyam234/gimg/process"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/tgdrive/teldrive/v2/internal/images"
	"github.com/tgdrive/teldrive/v2/internal/transfer"
)

type AlbumShare struct {
	ID               uuid.UUID  `json:"id"`
	AlbumID          uuid.UUID  `json:"albumId"`
	Token            string     `json:"token"`
	RequiresPassword bool       `json:"requiresPassword"`
	AllowDownload    bool       `json:"allowDownload"`
	ExpiresAt        *time.Time `json:"expiresAt,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
}

type resolvedAlbumShare struct {
	ID            uuid.UUID
	AlbumID       uuid.UUID
	UserID        int64
	Token         string
	PasswordHash  *string
	AllowDownload bool
	ExpiresAt     *time.Time
	Title         string
	Description   string
}

type PublicAlbumResponse struct {
	Token            string      `json:"token"`
	Title            string      `json:"title"`
	Description      string      `json:"description"`
	AllowDownload    bool        `json:"allowDownload"`
	RequiresPassword bool        `json:"requiresPassword"`
	Unlocked         bool        `json:"unlocked"`
	ExpiresAt        *time.Time  `json:"expiresAt,omitempty"`
	ItemCount        int         `json:"itemCount"`
	Items            []MediaItem `json:"items"`
}

func (s *Store) CreateAlbumShare(ctx context.Context, userID int64, albumID uuid.UUID, password string, allowDownload bool, expiresAt *time.Time) (AlbumShare, error) {
	albumsTbl := s.tbl("gallery_albums")
	sharesTbl := s.tbl("gallery_album_shares")

	var owns bool
	if err := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE id = $1 AND user_id = $2)`, albumsTbl), albumID, userID).Scan(&owns); err != nil {
		return AlbumShare{}, err
	}
	if !owns {
		return AlbumShare{}, ErrNotFound
	}

	var tokenBytes [24]byte
	if _, err := cryptorand.Read(tokenBytes[:]); err != nil {
		return AlbumShare{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes[:])

	var passHash *string
	if trimmed := strings.TrimSpace(password); trimmed != "" {
		hashed, err := bcrypt.GenerateFromPassword([]byte(trimmed), bcrypt.DefaultCost)
		if err != nil {
			return AlbumShare{}, fmt.Errorf("hash share password: %w", err)
		}
		h := string(hashed)
		passHash = &h
	}

	var share AlbumShare
	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO %s (album_id, user_id, token, password_hash, allow_download, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, album_id, token, (password_hash IS NOT NULL), allow_download, expires_at, created_at
	`, sharesTbl), albumID, userID, token, passHash, allowDownload, expiresAt).Scan(
		&share.ID, &share.AlbumID, &share.Token, &share.RequiresPassword, &share.AllowDownload, &share.ExpiresAt, &share.CreatedAt,
	)
	if err != nil {
		return AlbumShare{}, fmt.Errorf("create album share: %w", err)
	}
	return share, nil
}

func (s *Store) ListAlbumShares(ctx context.Context, userID int64, albumID uuid.UUID) ([]AlbumShare, error) {
	sharesTbl := s.tbl("gallery_album_shares")
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT id, album_id, token, (password_hash IS NOT NULL), allow_download, expires_at, created_at
		FROM %s
		WHERE user_id = $1 AND album_id = $2 AND revoked_at IS NULL
		ORDER BY created_at DESC
	`, sharesTbl), userID, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AlbumShare, 0)
	for rows.Next() {
		var sh AlbumShare
		if err := rows.Scan(&sh.ID, &sh.AlbumID, &sh.Token, &sh.RequiresPassword, &sh.AllowDownload, &sh.ExpiresAt, &sh.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

func (s *Store) RevokeAlbumShare(ctx context.Context, userID int64, shareID uuid.UUID) error {
	sharesTbl := s.tbl("gallery_album_shares")
	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL
	`, sharesTbl), shareID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ResolvePublicAlbumShare(ctx context.Context, token string) (resolvedAlbumShare, error) {
	sharesTbl := s.tbl("gallery_album_shares")
	albumsTbl := s.tbl("gallery_albums")

	var res resolvedAlbumShare
	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT sh.id, sh.album_id, sh.user_id, sh.token, sh.password_hash, sh.allow_download, sh.expires_at, a.title, a.description
		FROM %s sh
		INNER JOIN %s a ON a.id = sh.album_id
		WHERE sh.token = $1
			AND sh.revoked_at IS NULL
			AND (sh.expires_at IS NULL OR sh.expires_at > now())
	`, sharesTbl, albumsTbl), strings.TrimSpace(token)).Scan(
		&res.ID, &res.AlbumID, &res.UserID, &res.Token, &res.PasswordHash, &res.AllowDownload, &res.ExpiresAt, &res.Title, &res.Description,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return resolvedAlbumShare{}, ErrNotFound
	}
	return res, err
}

func (s *Store) GetPublicAlbumFile(ctx context.Context, albumID uuid.UUID, userID int64, fileID uuid.UUID) (name, mimeType string, size int64, mediaType MediaType, generation int64, modTime time.Time, err error) {
	afTbl := s.tbl("gallery_album_files")
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	var mt string
	err = s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT
			f.name,
			COALESCE(f.mime_type, ''),
			COALESCE(f.size, 0),
			COALESCE(m.media_type, CASE WHEN %s THEN 'video' ELSE 'photo' END),
			f.generation,
			f.mod_time
		FROM %s af
		INNER JOIN %s f ON f.id = af.file_id
		LEFT JOIN %s m ON m.file_id = f.id
		WHERE af.album_id = $1 AND f.user_id = $2 AND f.id = $3 AND f.status = 'active' AND f.kind = 'file'
	`, videoOnlyPredicate, afTbl, filesTbl, metaTbl), albumID, userID, fileID).Scan(
		&name, &mimeType, &size, &mt, &generation, &modTime,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", 0, "", 0, time.Time{}, ErrNotFound
	}
	return name, mimeType, size, MediaType(mt), generation, modTime, err
}

func albumShareCookieName(token string) string {
	sum := sha256.Sum256([]byte("album-share:" + token))
	return "tg_ashare_" + hex.EncodeToString(sum[:8])
}

func albumShareCookieValue(token, passwordHash string) string {
	sum := sha256.Sum256([]byte("album-unlock:" + token + ":" + passwordHash))
	return hex.EncodeToString(sum[:16])
}

func (sh resolvedAlbumShare) isUnlocked(r *http.Request) bool {
	if sh.PasswordHash == nil || *sh.PasswordHash == "" {
		return true
	}
	if hdr := strings.TrimSpace(r.Header.Get("X-Share-Password")); hdr != "" {
		if bcrypt.CompareHashAndPassword([]byte(*sh.PasswordHash), []byte(hdr)) == nil {
			return true
		}
	}
	if c, err := r.Cookie(albumShareCookieName(sh.Token)); err == nil {
		want := albumShareCookieValue(sh.Token, *sh.PasswordHash)
		if subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1 {
			return true
		}
	}
	return false
}

// --- Owner Share Management Handlers ---

func (h *HTTPHandler) handleListAlbumShares(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albumID, err := uuid.Parse(chi.URLParam(r, "albumId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
		return
	}
	shares, err := h.store.ListAlbumShares(r.Context(), userID, albumID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "list_shares_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": shares})
}

func (h *HTTPHandler) handleCreateAlbumShare(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albumID, err := uuid.Parse(chi.URLParam(r, "albumId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
		return
	}
	var body struct {
		Password       string `json:"password"`
		AllowDownload  *bool  `json:"allowDownload"`
		ExpiresInHours int    `json:"expiresInHours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	allowDownload := true
	if body.AllowDownload != nil {
		allowDownload = *body.AllowDownload
	}
	var expiresAt *time.Time
	if body.ExpiresInHours > 0 {
		t := time.Now().UTC().Add(time.Duration(body.ExpiresInHours) * time.Hour)
		expiresAt = &t
	}
	share, err := h.store.CreateAlbumShare(r.Context(), userID, albumID, body.Password, allowDownload, expiresAt)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Album not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "create_share_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, share)
}

func (h *HTTPHandler) handleRevokeAlbumShare(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	shareID, err := uuid.Parse(chi.URLParam(r, "shareId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_share_id", "Invalid share ID.")
		return
	}
	if err := h.store.RevokeAlbumShare(r.Context(), userID, shareID); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Share link not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "revoke_share_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Public (Unauthenticated) Album Gallery Handlers ---

func (h *HTTPHandler) handlePublicAlbumGet(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	share, err := h.store.ResolvePublicAlbumShare(r.Context(), token)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "share_not_found", "This shared album link is invalid, expired, or revoked.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "share_error", err.Error())
		return
	}

	unlocked := share.isUnlocked(r)
	resp := PublicAlbumResponse{
		Token:            share.Token,
		Title:            share.Title,
		Description:      share.Description,
		AllowDownload:    share.AllowDownload,
		RequiresPassword: share.PasswordHash != nil && *share.PasswordHash != "",
		Unlocked:         unlocked,
		ExpiresAt:        share.ExpiresAt,
		Items:            []MediaItem{},
	}
	if unlocked {
		timeline, err := h.store.Timeline(r.Context(), share.UserID, TimelineQuery{
			AlbumID: &share.AlbumID,
			Limit:   200,
			Cursor:  r.URL.Query().Get("cursor"),
		})
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "share_items_error", err.Error())
			return
		}
		resp.Items = timeline.Items
		resp.ItemCount = len(timeline.Items)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *HTTPHandler) handlePublicAlbumUnlock(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	share, err := h.store.ResolvePublicAlbumShare(r.Context(), token)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "share_not_found", "Shared album link not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "share_error", err.Error())
		return
	}
	if share.PasswordHash == nil || *share.PasswordHash == "" {
		writeJSON(w, http.StatusOK, map[string]any{"unlocked": true})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(*share.PasswordHash), []byte(strings.TrimSpace(body.Password))) != nil {
		writeJSONError(w, http.StatusForbidden, "wrong_password", "Incorrect album password.")
		return
	}
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     albumShareCookieName(share.Token),
		Value:    albumShareCookieValue(share.Token, *share.PasswordHash),
		Path:     "/",
		MaxAge:   86400 * 7,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"unlocked": true})
}

func (h *HTTPHandler) handlePublicAlbumItemThumb(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	fileID, err := uuid.Parse(chi.URLParam(r, "fileId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_file_id", "Invalid file ID.")
		return
	}
	share, err := h.store.ResolvePublicAlbumShare(r.Context(), token)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "share_not_found", "Shared album link not found.")
		return
	}
	if !share.isUnlocked(r) {
		writeJSONError(w, http.StatusForbidden, "password_required", "Album password required.")
		return
	}
	name, _, size, mediaType, generation, _, err := h.store.GetPublicAlbumFile(r.Context(), share.AlbumID, share.UserID, fileID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "Item not found in this album.")
		return
	}

	if mediaType == MediaTypeVideo {
		if h.indexer == nil {
			writeJSONError(w, http.StatusNotFound, "no_thumb", "Video thumbnail unavailable.")
			return
		}
		data, readErr := os.ReadFile(h.indexer.VideoThumbPath(share.UserID, fileID))
		if readErr != nil {
			h.indexer.Trigger()
			writeJSONError(w, http.StatusNotFound, "thumb_pending", "Video thumbnail pending.")
			return
		}
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	// Photo thumbnail via Teldrive's WebP disk-cached image processor
	width := 480
	if rawW, err := strconv.Atoi(r.URL.Query().Get("w")); err == nil && rawW >= 64 && rawW <= images.MaxDimension {
		width = rawW
	}
	if h.images == nil || h.downloader == nil || size > images.MaxInputBytes {
		h.handlePublicAlbumItemContent(w, r)
		return
	}

	var out bytes.Buffer
	source := process.Source{
		Key:     fmt.Sprintf("%d/%s", share.UserID, fileID),
		Version: fmt.Sprintf("gen-%d", generation),
		Open: func(ctx context.Context) (io.ReadCloser, error) {
			dl, err := h.downloader.Open(ctx, transfer.DownloadRequest{
				UserID: share.UserID,
				FileID: fileID,
				Length: -1,
			})
			if err != nil {
				return nil, err
			}
			return dl.Reader, nil
		},
	}
	if err := h.images.Transform(r.Context(), &out, source, width, width, 80); err != nil {
		h.handlePublicAlbumItemContent(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s.webp"`, sanitizeHeaderName(name)))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Content-Length", strconv.Itoa(out.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = out.WriteTo(w)
}

func (h *HTTPHandler) handlePublicAlbumItemContent(w http.ResponseWriter, r *http.Request) {
	if h.downloader == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "downloader_unavailable", "Media downloader unavailable.")
		return
	}
	token := chi.URLParam(r, "token")
	fileID, err := uuid.Parse(chi.URLParam(r, "fileId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_file_id", "Invalid file ID.")
		return
	}
	share, err := h.store.ResolvePublicAlbumShare(r.Context(), token)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "share_not_found", "Shared album link not found.")
		return
	}
	if !share.isUnlocked(r) {
		writeJSONError(w, http.StatusForbidden, "password_required", "Album password required.")
		return
	}
	isDownload := r.URL.Query().Get("download") == "1" || r.URL.Query().Get("d") == "1"
	if isDownload && !share.AllowDownload {
		writeJSONError(w, http.StatusForbidden, "download_disabled", "Downloading is disabled for this shared album.")
		return
	}

	name, _, size, _, _, modTime, err := h.store.GetPublicAlbumFile(r.Context(), share.AlbumID, share.UserID, fileID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "not_found", "Item not found in this album.")
		return
	}

	start := int64(0)
	end := size - 1
	partial := false
	if hdr := strings.TrimSpace(r.Header.Get("Range")); strings.HasPrefix(hdr, "bytes=") && size > 0 {
		spec := strings.TrimPrefix(hdr, "bytes=")
		parts := strings.SplitN(spec, "-", 2)
		if len(parts) == 2 {
			if parts[0] != "" {
				if v, err := strconv.ParseInt(parts[0], 10, 64); err == nil && v >= 0 {
					start = v
				}
			}
			if parts[1] != "" {
				if v, err := strconv.ParseInt(parts[1], 10, 64); err == nil && v >= start && v < size {
					end = v
				}
			}
			partial = true
		}
	}
	if size > 0 && start >= size {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	length := end - start + 1
	if size == 0 {
		length = 0
	}

	dl, err := h.downloader.Open(r.Context(), transfer.DownloadRequest{
		UserID:     share.UserID,
		FileID:     fileID,
		Offset:     start,
		Length:     length,
		Attachment: isDownload,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "stream_failed", "Failed to read media from Telegram.")
		return
	}
	defer dl.Reader.Close()

	disp := "inline"
	if isDownload {
		disp = "attachment"
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", dl.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disp, sanitizeHeaderName(name)))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Last-Modified", modTime.UTC().Format(http.TimeFormat))
	w.Header().Set("X-Accel-Buffering", "no")
	if partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	if length > 0 {
		_, _ = io.CopyN(w, dl.Reader, length)
	}
}

func sanitizeHeaderName(name string) string {
	return strings.NewReplacer(`"`, "_", "\r", "", "\n", "").Replace(name)
}
