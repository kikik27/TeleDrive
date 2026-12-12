package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/tgdrive/teldrive/v2/internal/images"
	"github.com/tgdrive/teldrive/v2/internal/principal"
	"github.com/tgdrive/teldrive/v2/internal/transfer"
)

type Authenticator interface {
	AuthenticateBearer(context.Context, string) (principal.Identity, error)
	AuthenticateAPIKey(context.Context, string) (principal.Identity, error)
}

type HTTPHandler struct {
	store      *Store
	indexer    *Indexer
	importer   *Importer
	downloader *transfer.Downloader
	images     *images.Service
	tunnel     *TunnelManager
	auth       Authenticator
	router     chi.Router
}

func NewHTTPHandler(
	store *Store,
	indexer *Indexer,
	importer *Importer,
	downloader *transfer.Downloader,
	imageSvc *images.Service,
	tunnel *TunnelManager,
	auth Authenticator,
) *HTTPHandler {
	h := &HTTPHandler{
		store:      store,
		indexer:    indexer,
		importer:   importer,
		downloader: downloader,
		images:     imageSvc,
		tunnel:     tunnel,
		auth:       auth,
	}
	r := chi.NewRouter()

	// Unauthenticated public shared album gallery endpoints (protected by share token + optional password)
	r.Get("/v1/gallery/public/albums/{token}", h.handlePublicAlbumGet)
	r.Post("/v1/gallery/public/albums/{token}/unlock", h.handlePublicAlbumUnlock)
	r.Get("/v1/gallery/public/albums/{token}/items/{fileId}/thumb", h.handlePublicAlbumItemThumb)
	r.Get("/v1/gallery/public/albums/{token}/items/{fileId}/content", h.handlePublicAlbumItemContent)

	// Authenticated gallery, albums, importer, and tunnel endpoints
	r.Group(func(pr chi.Router) {
		pr.Use(h.authMiddleware)

		pr.Get("/v1/gallery/timeline", h.handleTimeline)
		pr.Get("/v1/gallery/buckets", h.handleBuckets)
		pr.Get("/v1/gallery/stats", h.handleStats)
		pr.Post("/v1/gallery/index", h.handleTriggerIndex)
		pr.Get("/v1/gallery/{fileId}/thumb", h.handleVideoThumb)

		pr.Get("/v1/gallery/albums", h.handleListAlbums)
		pr.Post("/v1/gallery/albums", h.handleCreateAlbum)
		pr.Get("/v1/gallery/albums/{albumId}", h.handleGetAlbum)
		pr.Patch("/v1/gallery/albums/{albumId}", h.handleUpdateAlbum)
		pr.Delete("/v1/gallery/albums/{albumId}", h.handleDeleteAlbum)
		pr.Post("/v1/gallery/albums/{albumId}/items", h.handleAddAlbumItems)
		pr.Delete("/v1/gallery/albums/{albumId}/items", h.handleRemoveAlbumItems)

		pr.Get("/v1/gallery/albums/{albumId}/shares", h.handleListAlbumShares)
		pr.Post("/v1/gallery/albums/{albumId}/shares", h.handleCreateAlbumShare)
		pr.Delete("/v1/gallery/albums/shares/{shareId}", h.handleRevokeAlbumShare)

		pr.Get("/v1/gallery/import/dialogs", h.handleListDialogs)
		pr.Post("/v1/gallery/import/start", h.handleStartImport)
		pr.Get("/v1/gallery/import/status", h.handleImportStatus)
		pr.Post("/v1/gallery/import/cancel", h.handleCancelImport)

		pr.Get("/v1/gallery/tunnel/status", h.handleTunnelStatus)
		pr.Post("/v1/gallery/tunnel/start", h.handleTunnelStart)
		pr.Post("/v1/gallery/tunnel/stop", h.handleTunnelStop)
		pr.Post("/v1/gallery/tunnel/public-url", h.handleTunnelPublicURL)

		pr.Get("/v1/gallery/suggestions", h.handleSuggestedAlbums)
		pr.Post("/v1/gallery/suggestions/accept", h.handleAcceptSuggestion)
		pr.Post("/v1/gallery/suggestions/dismiss", h.handleDismissSuggestion)
		pr.Get("/v1/gallery/places", h.handleListPlaces)
		pr.Get("/v1/gallery/map", h.handleListMapPins)
		pr.Get("/v1/gallery/cameras", h.handleListCameras)
		pr.Get("/v1/gallery/memories", h.handleListMemories)
		pr.Get("/v1/gallery/duplicates", h.handleListDuplicates)
		pr.Post("/v1/gallery/archive", h.handleSetArchive)
		pr.Post("/v1/gallery/uploads/check-duplicates", h.handleCheckUploadDuplicates)
	})

	h.router = r
	return h
}

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.router.ServeHTTP(w, r)
}

func (h *HTTPHandler) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.auth == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "auth_unavailable", "Authentication service is unavailable.")
			return
		}
		var (
			identity principal.Identity
			err      error
		)
		if apiKey := strings.TrimSpace(r.Header.Get("X-API-Key")); apiKey != "" {
			identity, err = h.auth.AuthenticateAPIKey(r.Context(), apiKey)
		} else if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authz), "bearer ") {
			token := strings.TrimSpace(authz[7:])
			identity, err = h.auth.AuthenticateBearer(r.Context(), token)
		} else if cookie, cErr := r.Cookie("teldrive_access"); cErr == nil && strings.TrimSpace(cookie.Value) != "" {
			identity, err = h.auth.AuthenticateBearer(r.Context(), cookie.Value)
		} else {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Authentication required.")
			return
		}
		if err != nil || identity.UserID <= 0 {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired session.")
			return
		}
		next.ServeHTTP(w, r.WithContext(principal.WithIdentity(r.Context(), identity)))
	})
}

func userIDFromRequest(r *http.Request) int64 {
	id, ok := principal.FromContext(r.Context())
	if !ok {
		return 0
	}
	return id.UserID
}

func (h *HTTPHandler) handleTimeline(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	var albumID *uuid.UUID
	if rawAlbum := strings.TrimSpace(q.Get("albumId")); rawAlbum != "" {
		parsed, err := uuid.Parse(rawAlbum)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
			return
		}
		albumID = &parsed
	}
	resp, err := h.store.Timeline(r.Context(), userID, TimelineQuery{
		Cursor:     q.Get("cursor"),
		Limit:      limit,
		MediaType:  q.Get("mediaType"),
		Bookmarked: strings.EqualFold(q.Get("bookmarked"), "true"),
		Archived:   strings.EqualFold(q.Get("archived"), "true"),
		Bucket:     q.Get("bucket"),
		Place:      q.Get("place"),
		Camera:     q.Get("camera"),
		AlbumID:    albumID,
		Search:     q.Get("q"),
	})
	if err != nil {
		if errors.Is(err, ErrInvalidInput) {
			writeJSONError(w, http.StatusBadRequest, "invalid_query", "Invalid timeline query parameters.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "timeline_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *HTTPHandler) handleBuckets(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	q := r.URL.Query()
	var albumID *uuid.UUID
	if rawAlbum := strings.TrimSpace(q.Get("albumId")); rawAlbum != "" {
		parsed, err := uuid.Parse(rawAlbum)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
			return
		}
		albumID = &parsed
	}
	buckets, err := h.store.Buckets(r.Context(), userID, q.Get("mediaType"), strings.EqualFold(q.Get("bookmarked"), "true"), albumID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "buckets_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": buckets})
}

func (h *HTTPHandler) handleStats(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	stats, err := h.store.Stats(r.Context(), userID, h.indexer != nil && h.indexer.FFmpegAvailable())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "stats_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (h *HTTPHandler) handleTriggerIndex(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	seeded, err := h.store.SeedMissingMetadata(r.Context(), userID, 1000)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "index_error", err.Error())
		return
	}
	var rescanned int64
	if strings.EqualFold(r.URL.Query().Get("rescan"), "true") {
		rescanned, _ = h.store.RescanMetadata(r.Context(), userID)
	}
	if h.indexer != nil {
		h.indexer.Trigger()
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"seeded":    seeded,
		"rescanned": rescanned,
		"queued":    true,
	})
}

func (h *HTTPHandler) handleVideoThumb(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	fileID, err := uuid.Parse(chi.URLParam(r, "fileId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_file_id", "Invalid file ID.")
		return
	}
	_, _, mediaType, generation, err := h.store.GetFileMetaForThumb(r.Context(), userID, fileID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "not_found", "File not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "thumb_error", err.Error())
		return
	}
	if mediaType != MediaTypeVideo || h.indexer == nil {
		writeJSONError(w, http.StatusNotFound, "no_video_thumb", "Video thumbnail is not available for this item.")
		return
	}
	path := h.indexer.VideoThumbPath(userID, fileID)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			h.indexer.Trigger()
			writeJSONError(w, http.StatusNotFound, "thumb_pending", "Video thumbnail is being generated.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "thumb_read_error", err.Error())
		return
	}
	etag := `"` + fileID.String() + "-" + strconv.FormatInt(generation, 10) + `"`
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", etag)
	if strings.TrimSpace(r.Header.Get("If-None-Match")) == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (h *HTTPHandler) handleListAlbums(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albums, err := h.store.ListAlbums(r.Context(), userID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "albums_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": albums})
}

func (h *HTTPHandler) handleCreateAlbum(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	var body struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	album, err := h.store.CreateAlbum(r.Context(), userID, body.Title, body.Description)
	if err != nil {
		if errors.Is(err, ErrInvalidInput) {
			writeJSONError(w, http.StatusBadRequest, "invalid_album", "Album title is required.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "create_album_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, album)
}

func (h *HTTPHandler) handleGetAlbum(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albumID, err := uuid.Parse(chi.URLParam(r, "albumId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
		return
	}
	album, err := h.store.GetAlbum(r.Context(), userID, albumID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Album not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "album_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, album)
}

func (h *HTTPHandler) handleUpdateAlbum(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albumID, err := uuid.Parse(chi.URLParam(r, "albumId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
		return
	}
	var body struct {
		Title       *string    `json:"title"`
		Description *string    `json:"description"`
		CoverFileID *uuid.UUID `json:"coverFileId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	album, err := h.store.UpdateAlbum(r.Context(), userID, albumID, body.Title, body.Description, body.CoverFileID)
	if err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			writeJSONError(w, http.StatusNotFound, "not_found", "Album not found.")
		case errors.Is(err, ErrInvalidInput):
			writeJSONError(w, http.StatusBadRequest, "invalid_album", "Album title cannot be blank.")
		default:
			writeJSONError(w, http.StatusInternalServerError, "update_album_error", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, album)
}

func (h *HTTPHandler) handleDeleteAlbum(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albumID, err := uuid.Parse(chi.URLParam(r, "albumId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
		return
	}
	if err := h.store.DeleteAlbum(r.Context(), userID, albumID); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Album not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "delete_album_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *HTTPHandler) handleAddAlbumItems(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albumID, err := uuid.Parse(chi.URLParam(r, "albumId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
		return
	}
	var body struct {
		FileIDs []uuid.UUID `json:"fileIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	added, err := h.store.AddFilesToAlbum(r.Context(), userID, albumID, body.FileIDs)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Album not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "album_items_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

func (h *HTTPHandler) handleRemoveAlbumItems(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	albumID, err := uuid.Parse(chi.URLParam(r, "albumId"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_album_id", "Invalid album ID.")
		return
	}
	var body struct {
		FileIDs []uuid.UUID `json:"fileIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	removed, err := h.store.RemoveFilesFromAlbum(r.Context(), userID, albumID, body.FileIDs)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "not_found", "Album not found.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "album_items_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

func (h *HTTPHandler) handleListDialogs(w http.ResponseWriter, r *http.Request) {
	if h.importer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "importer_unavailable", "Telegram group importer is unavailable.")
		return
	}
	userID := userIDFromRequest(r)
	dialogs, err := h.importer.ListDialogs(r.Context(), userID)
	if err != nil {
		if errors.Is(err, ErrRunnerUnavailable) {
			writeJSONError(w, http.StatusServiceUnavailable, "importer_unavailable", err.Error())
			return
		}
		writeJSONError(w, http.StatusBadGateway, "telegram_dialogs_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": dialogs})
}

func (h *HTTPHandler) handleStartImport(w http.ResponseWriter, r *http.Request) {
	if h.importer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "importer_unavailable", "Telegram group importer is unavailable.")
		return
	}
	userID := userIDFromRequest(r)
	var req ImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid import request.")
		return
	}
	status, err := h.importer.StartImport(r.Context(), userID, req)
	if err != nil {
		switch {
		case errors.Is(err, ErrImportAlreadyRunning):
			writeJSONError(w, http.StatusConflict, "import_running", err.Error())
		case errors.Is(err, ErrInvalidInput):
			writeJSONError(w, http.StatusBadRequest, "invalid_import", "Select a valid group/channel and at least photos or videos.")
		default:
			writeJSONError(w, http.StatusInternalServerError, "import_start_error", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (h *HTTPHandler) handleImportStatus(w http.ResponseWriter, r *http.Request) {
	if h.importer == nil {
		writeJSON(w, http.StatusOK, ImportStatus{Status: "idle"})
		return
	}
	userID := userIDFromRequest(r)
	writeJSON(w, http.StatusOK, h.importer.Status(userID))
}

func (h *HTTPHandler) handleCancelImport(w http.ResponseWriter, r *http.Request) {
	if h.importer == nil {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": false})
		return
	}
	userID := userIDFromRequest(r)
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": h.importer.Cancel(userID)})
}

// --- Tunnel & Reverse Proxy Auto-Detect Handlers ---

func (h *HTTPHandler) handleTunnelStatus(w http.ResponseWriter, r *http.Request) {
	if h.tunnel == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "tunnel_unavailable", "Tunnel manager is unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, h.tunnel.Status(r))
}

func (h *HTTPHandler) handleTunnelStart(w http.ResponseWriter, r *http.Request) {
	if h.tunnel == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "tunnel_unavailable", "Tunnel manager is unavailable.")
		return
	}
	var body struct {
		Mode      string `json:"mode"` // "quick" | "token"
		Token     string `json:"token"`
		PublicURL string `json:"publicUrl"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	var (
		st  TunnelStatus
		err error
	)
	if strings.EqualFold(strings.TrimSpace(body.Mode), "token") {
		st, err = h.tunnel.StartToken(r.Context(), body.Token, body.PublicURL)
	} else {
		st, err = h.tunnel.StartQuick(r.Context())
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrCloudflaredMissing):
			writeJSONError(w, http.StatusPreconditionFailed, "cloudflared_missing", "cloudflared is not installed on this host. Install it or run behind Traefik/Docker.")
		case errors.Is(err, ErrTunnelRunning):
			writeJSONError(w, http.StatusConflict, "tunnel_running", "A tunnel is already running.")
		case errors.Is(err, ErrInvalidInput):
			writeJSONError(w, http.StatusBadRequest, "invalid_tunnel_input", "Provide a valid Cloudflare Tunnel token and optional public URL.")
		default:
			writeJSONError(w, http.StatusInternalServerError, "tunnel_start_error", err.Error())
		}
		return
	}
	// Re-evaluate status with current request context for detected proxy fields.
	st = h.tunnel.Status(r)
	writeJSON(w, http.StatusOK, st)
}

func (h *HTTPHandler) handleTunnelStop(w http.ResponseWriter, r *http.Request) {
	if h.tunnel != nil {
		h.tunnel.Stop()
	}
	if h.tunnel != nil {
		writeJSON(w, http.StatusOK, h.tunnel.Status(r))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"running": false})
}

func (h *HTTPHandler) handleTunnelPublicURL(w http.ResponseWriter, r *http.Request) {
	if h.tunnel == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "tunnel_unavailable", "Tunnel manager is unavailable.")
		return
	}
	var body struct {
		PublicURL string `json:"publicUrl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	if err := h.tunnel.SetCustomPublicURL(body.PublicURL); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_url", "Public URL must start with http:// or https:// and include a hostname.")
		return
	}
	writeJSON(w, http.StatusOK, h.tunnel.Status(r))
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}
