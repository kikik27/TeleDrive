package gallery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

type AlbumSuggestion struct {
	ClusterKey     string      `json:"clusterKey"`
	SuggestedTitle string      `json:"suggestedTitle"`
	LocationLabel  string      `json:"locationLabel,omitempty"`
	StartDate      time.Time   `json:"startDate"`
	EndDate        time.Time   `json:"endDate"`
	PhotoCount     int         `json:"photoCount"`
	VideoCount     int         `json:"videoCount"`
	TotalCount     int         `json:"totalCount"`
	FileIDs        []uuid.UUID `json:"fileIds"`
	PreviewItems   []MediaItem `json:"previewItems"`
}

type PlaceSummary struct {
	City        string     `json:"city"`
	Region      string     `json:"region,omitempty"`
	Country     string     `json:"country,omitempty"`
	ItemCount   int64      `json:"itemCount"`
	CoverFileID *uuid.UUID `json:"coverFileId,omitempty"`
	CoverName   string     `json:"coverName,omitempty"`
	CoverType   MediaType  `json:"coverType,omitempty"`
	Latitude    *float64   `json:"latitude,omitempty"`
	Longitude   *float64   `json:"longitude,omitempty"`
	LatestAt    time.Time  `json:"latestAt"`
}

type MapPin struct {
	FileID     uuid.UUID `json:"fileId"`
	Name       string    `json:"name"`
	MediaType  MediaType `json:"mediaType"`
	Latitude   float64   `json:"latitude"`
	Longitude  float64   `json:"longitude"`
	City       string    `json:"city,omitempty"`
	TakenAt    time.Time `json:"takenAt"`
	Generation int64     `json:"generation"`
}

type CameraSummary struct {
	Make      string `json:"make,omitempty"`
	Model     string `json:"model"`
	ItemCount int64  `json:"itemCount"`
}

type MemoryGroup struct {
	Key       string      `json:"key"`
	Title     string      `json:"title"`
	Subtitle  string      `json:"subtitle"`
	YearsAgo  int         `json:"yearsAgo"`
	ItemCount int         `json:"itemCount"`
	Items     []MediaItem `json:"items"`
}

type DuplicateGroup struct {
	Key          string      `json:"key"`
	Reason       string      `json:"reason"` // "exact_hash" | "name_size"
	Size         int64       `json:"size"`
	SavingsBytes int64       `json:"savingsBytes"`
	Items        []MediaItem `json:"items"`
}

// --- Smart Suggested Albums (Hybrid Time + GPS Clustering) ---

const (
	clusterMaxGap      = 48 * time.Hour
	clusterMaxDistKm   = 150.0
	clusterMinItems    = 3
	maxSuggestionsOut  = 12
)

func (s *Store) SuggestedAlbums(ctx context.Context, userID int64) ([]AlbumSuggestion, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")
	afTbl := s.tbl("gallery_album_files")
	dismissTbl := s.tbl("gallery_dismissed_suggestions")

	dismissed := make(map[string]struct{})
	if dRows, err := s.pool.Query(ctx, fmt.Sprintf(`SELECT cluster_key FROM %s WHERE user_id = $1`, dismissTbl), userID); err == nil {
		for dRows.Next() {
			var k string
			if dRows.Scan(&k) == nil {
				dismissed[k] = struct{}{}
			}
		}
		dRows.Close()
	}

	// Load active, non-archived media that are NOT yet in any album (up to 3,000 most recent).
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT
			f.id,
			f.name,
			COALESCE(f.mime_type, ''),
			COALESCE(f.size, 0),
			COALESCE(m.media_type, CASE WHEN %s THEN 'video' ELSE 'photo' END),
			COALESCE(m.taken_at, f.mod_time) AS eff_taken_at,
			f.mod_time,
			m.width,
			m.height,
			m.duration_ms,
			m.latitude,
			m.longitude,
			m.location_city,
			m.location_region,
			m.location_country,
			COALESCE(m.thumb_status, 'pending'),
			f.generation
		FROM %s f
		LEFT JOIN %s m ON m.file_id = f.id
		WHERE f.user_id = $1
			AND %s
			AND COALESCE(m.archived, FALSE) = FALSE
			AND NOT EXISTS (SELECT 1 FROM %s af WHERE af.file_id = f.id)
		ORDER BY eff_taken_at ASC, f.id ASC
		LIMIT 3000
	`, videoOnlyPredicate, filesTbl, metaTbl, mediaFilePredicate, afTbl), userID)
	if err != nil {
		return nil, fmt.Errorf("query unalbumed media for suggestions: %w", err)
	}
	defer rows.Close()

	var items []MediaItem
	for rows.Next() {
		var it MediaItem
		var mt, ts string
		if err := rows.Scan(
			&it.FileID, &it.Name, &it.MIMEType, &it.Size, &mt, &it.TakenAt, &it.ModTime,
			&it.Width, &it.Height, &it.DurationMs,
			&it.Latitude, &it.Longitude, &it.LocationCity, &it.LocationRegion, &it.LocationCountry,
			&ts, &it.Generation,
		); err != nil {
			return nil, err
		}
		it.MediaType = MediaType(mt)
		it.ThumbStatus = ThumbStatus(ts)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return clusterSuggestedAlbums(items, dismissed), nil
}

func clusterSuggestedAlbums(items []MediaItem, dismissed map[string]struct{}) []AlbumSuggestion {
	if len(items) < clusterMinItems {
		return []AlbumSuggestion{}
	}

	var clusters [][]MediaItem
	var current []MediaItem

	for _, item := range items {
		if len(current) == 0 {
			current = []MediaItem{item}
			continue
		}
		prev := current[len(current)-1]
		gap := item.TakenAt.Sub(prev.TakenAt)
		split := gap > clusterMaxGap

		// If both items have GPS coordinates and jumped > 150 km, split into a separate trip cluster.
		if !split && prev.Latitude != nil && prev.Longitude != nil && item.Latitude != nil && item.Longitude != nil {
			if HaversineKm(*prev.Latitude, *prev.Longitude, *item.Latitude, *item.Longitude) > clusterMaxDistKm {
				split = true
			}
		}

		if split {
			clusters = append(clusters, current)
			current = []MediaItem{item}
		} else {
			current = append(current, item)
		}
	}
	if len(current) > 0 {
		clusters = append(clusters, current)
	}

	suggestions := make([]AlbumSuggestion, 0)
	// Walk newest clusters first
	for i := len(clusters) - 1; i >= 0; i-- {
		c := clusters[i]
		if len(c) < clusterMinItems {
			continue
		}
		start := c[0].TakenAt.UTC()
		end := c[len(c)-1].TakenAt.UTC()

		// Find most frequent city/region in this cluster
		cityCounts := make(map[string]int)
		regionByCity := make(map[string]string)
		photoCount, videoCount := 0, 0
		fileIDs := make([]uuid.UUID, 0, len(c))
		for _, it := range c {
			fileIDs = append(fileIDs, it.FileID)
			if it.MediaType == MediaTypeVideo {
				videoCount++
			} else {
				photoCount++
			}
			if it.LocationCity != nil && strings.TrimSpace(*it.LocationCity) != "" {
				city := strings.TrimSpace(*it.LocationCity)
				cityCounts[city]++
				if it.LocationRegion != nil && strings.TrimSpace(*it.LocationRegion) != "" {
					regionByCity[city] = strings.TrimSpace(*it.LocationRegion)
				}
			}
		}

		topCity := ""
		topCount := 0
		for city, cnt := range cityCounts {
			if cnt > topCount {
				topCity = city
				topCount = cnt
			}
		}

		if topCity != "" {
			topCity = cleanPlaceName(topCity)
		}
		locLabel := topCity
		if topCity != "" && regionByCity[topCity] != "" {
			cleanReg := cleanPlaceName(regionByCity[topCity])
			if cleanReg != "" && !strings.EqualFold(topCity, cleanReg) {
				locLabel = topCity + ", " + cleanReg
			}
		}

		dateLabel := formatSuggestionDateRange(start, end)
		title := "Moments · " + dateLabel
		if locLabel != "" {
			title = "Trip to " + locLabel
		} else if end.Sub(start) >= 18*time.Hour {
			title = "Trip · " + dateLabel
		}

		keyRaw := fmt.Sprintf("%s|%s|%s", start.Format("2006-01-02"), end.Format("2006-01-02"), strings.ToLower(topCity))
		sum := sha256.Sum256([]byte(keyRaw))
		clusterKey := hex.EncodeToString(sum[:8])

		if _, skip := dismissed[clusterKey]; skip {
			continue
		}

		// Pick up to 4 preview items (prefer photos first, then videos)
		previews := make([]MediaItem, 0, 4)
		for _, it := range c {
			if it.MediaType == MediaTypePhoto && len(previews) < 4 {
				previews = append(previews, it)
			}
		}
		for _, it := range c {
			if len(previews) >= 4 {
				break
			}
			if it.MediaType == MediaTypeVideo {
				previews = append(previews, it)
			}
		}

		suggestions = append(suggestions, AlbumSuggestion{
			ClusterKey:     clusterKey,
			SuggestedTitle: title,
			LocationLabel:  locLabel,
			StartDate:      start,
			EndDate:        end,
			PhotoCount:     photoCount,
			VideoCount:     videoCount,
			TotalCount:     len(c),
			FileIDs:        fileIDs,
			PreviewItems:   previews,
		})
		if len(suggestions) >= maxSuggestionsOut {
			break
		}
	}
	return suggestions
}

func formatSuggestionDateRange(start, end time.Time) string {
	if start.Year() == end.Year() && start.Month() == end.Month() && start.Day() == end.Day() {
		return start.Format("Jan 2, 2006")
	}
	if start.Year() == end.Year() && start.Month() == end.Month() {
		return fmt.Sprintf("%s %d–%d, %d", start.Format("Jan"), start.Day(), end.Day(), start.Year())
	}
	if start.Year() == end.Year() {
		return fmt.Sprintf("%s – %s, %d", start.Format("Jan 2"), end.Format("Jan 2"), start.Year())
	}
	return fmt.Sprintf("%s – %s", start.Format("Jan 2, 2006"), end.Format("Jan 2, 2006"))
}

func (s *Store) DismissSuggestion(ctx context.Context, userID int64, clusterKey string) error {
	dismissTbl := s.tbl("gallery_dismissed_suggestions")
	_, err := s.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (user_id, cluster_key) VALUES ($1, $2) ON CONFLICT DO NOTHING
	`, dismissTbl), userID, strings.TrimSpace(clusterKey))
	return err
}

// --- Places & Map ---

func (s *Store) ListPlaces(ctx context.Context, userID int64) ([]PlaceSummary, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		WITH ranked AS (
			SELECT
				m.location_city AS city,
				COALESCE(m.location_region, '') AS region,
				COALESCE(m.location_country, '') AS country,
				f.id AS file_id,
				f.name AS file_name,
				m.media_type,
				m.latitude,
				m.longitude,
				COALESCE(m.taken_at, f.mod_time) AS eff_taken_at,
				ROW_NUMBER() OVER (
					PARTITION BY LOWER(m.location_city), LOWER(COALESCE(m.location_country, ''))
					ORDER BY (m.media_type = 'photo') DESC, COALESCE(m.taken_at, f.mod_time) DESC
				) AS rn,
				COUNT(*) OVER (
					PARTITION BY LOWER(m.location_city), LOWER(COALESCE(m.location_country, ''))
				) AS cnt
			FROM %s m
			INNER JOIN %s f ON f.id = m.file_id
			WHERE m.user_id = $1
				AND f.status = 'active'
				AND f.kind = 'file'
				AND COALESCE(m.archived, FALSE) = FALSE
				AND m.location_city IS NOT NULL
				AND length(btrim(m.location_city)) > 0
		)
		SELECT city, region, country, cnt, file_id, file_name, media_type, latitude, longitude, eff_taken_at
		FROM ranked
		WHERE rn = 1
		ORDER BY cnt DESC, eff_taken_at DESC
		LIMIT 100
	`, metaTbl, filesTbl), userID)
	if err != nil {
		return nil, fmt.Errorf("list places: %w", err)
	}
	defer rows.Close()

	places := make([]PlaceSummary, 0)
	for rows.Next() {
		var p PlaceSummary
		var mt string
		if err := rows.Scan(&p.City, &p.Region, &p.Country, &p.ItemCount, &p.CoverFileID, &p.CoverName, &mt, &p.Latitude, &p.Longitude, &p.LatestAt); err != nil {
			return nil, err
		}
		p.City = cleanPlaceName(p.City)
		p.Region = cleanPlaceName(p.Region)
		p.CoverType = MediaType(mt)
		places = append(places, p)
	}
	return places, rows.Err()
}

func (s *Store) ListMapPins(ctx context.Context, userID int64) ([]MapPin, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT f.id, f.name, m.media_type, m.latitude, m.longitude, COALESCE(m.location_city, ''), COALESCE(m.taken_at, f.mod_time), f.generation
		FROM %s m
		INNER JOIN %s f ON f.id = m.file_id
		WHERE m.user_id = $1
			AND f.status = 'active'
			AND f.kind = 'file'
			AND COALESCE(m.archived, FALSE) = FALSE
			AND m.latitude IS NOT NULL
			AND m.longitude IS NOT NULL
		ORDER BY COALESCE(m.taken_at, f.mod_time) DESC
		LIMIT 500
	`, metaTbl, filesTbl), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	pins := make([]MapPin, 0)
	for rows.Next() {
		var p MapPin
		var mt string
		if err := rows.Scan(&p.FileID, &p.Name, &mt, &p.Latitude, &p.Longitude, &p.City, &p.TakenAt, &p.Generation); err != nil {
			return nil, err
		}
		p.MediaType = MediaType(mt)
		pins = append(pins, p)
	}
	return pins, rows.Err()
}

// --- Cameras ---

func (s *Store) ListCameras(ctx context.Context, userID int64) ([]CameraSummary, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT COALESCE(MAX(m.camera_make), ''), m.camera_model, COUNT(*)::BIGINT
		FROM %s m
		INNER JOIN %s f ON f.id = m.file_id
		WHERE m.user_id = $1
			AND f.status = 'active'
			AND f.kind = 'file'
			AND m.camera_model IS NOT NULL
			AND length(btrim(m.camera_model)) > 0
		GROUP BY m.camera_model
		ORDER BY 3 DESC, 2 ASC
		LIMIT 40
	`, metaTbl, filesTbl), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]CameraSummary, 0)
	for rows.Next() {
		var c CameraSummary
		if err := rows.Scan(&c.Make, &c.Model, &c.ItemCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// --- Memories ("On This Day" / "This Month in Past Years") ---

func (s *Store) ListMemories(ctx context.Context, userID int64, now time.Time) ([]MemoryGroup, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")
	bmTbl := s.tbl("file_bookmarks")

	now = now.UTC()
	curYear := now.Year()
	curMonth := int(now.Month())
	curDay := now.Day()

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT
			f.id,
			f.name,
			COALESCE(f.mime_type, ''),
			COALESCE(f.size, 0),
			COALESCE(m.media_type, CASE WHEN %s THEN 'video' ELSE 'photo' END),
			COALESCE(m.taken_at, f.mod_time) AS eff_taken_at,
			f.mod_time,
			m.width,
			m.height,
			m.duration_ms,
			m.camera_make,
			m.camera_model,
			m.latitude,
			m.longitude,
			m.location_city,
			m.location_region,
			m.location_country,
			COALESCE(m.archived, FALSE),
			(b.file_id IS NOT NULL) AS bookmarked,
			COALESCE(m.thumb_status, 'pending'),
			f.generation
		FROM %s f
		LEFT JOIN %s m ON m.file_id = f.id
		LEFT JOIN %s b ON b.file_id = f.id AND b.user_id = f.user_id
		WHERE f.user_id = $1
			AND %s
			AND COALESCE(m.archived, FALSE) = FALSE
			AND EXTRACT(YEAR FROM COALESCE(m.taken_at, f.mod_time) AT TIME ZONE 'UTC')::INT < $2
			AND EXTRACT(MONTH FROM COALESCE(m.taken_at, f.mod_time) AT TIME ZONE 'UTC')::INT = $3
		ORDER BY eff_taken_at DESC
		LIMIT 200
	`, videoOnlyPredicate, filesTbl, metaTbl, bmTbl, mediaFilePredicate), userID, curYear, curMonth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byYear := make(map[int][]MediaItem)
	var years []int
	for rows.Next() {
		var it MediaItem
		var mt, ts string
		if err := rows.Scan(
			&it.FileID, &it.Name, &it.MIMEType, &it.Size, &mt, &it.TakenAt, &it.ModTime,
			&it.Width, &it.Height, &it.DurationMs, &it.CameraMake, &it.CameraModel,
			&it.Latitude, &it.Longitude, &it.LocationCity, &it.LocationRegion, &it.LocationCountry,
			&it.Archived, &it.Bookmarked, &ts, &it.Generation,
		); err != nil {
			return nil, err
		}
		it.MediaType = MediaType(mt)
		it.ThumbStatus = ThumbStatus(ts)
		y := it.TakenAt.UTC().Year()
		if _, exists := byYear[y]; !exists {
			years = append(years, y)
		}
		byYear[y] = append(byYear[y], it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	slices.SortFunc(years, func(a, b int) int { return b - a })
	groups := make([]MemoryGroup, 0, len(years))
	for _, y := range years {
		all := byYear[y]
		// Prefer items within +/- 4 days of today if available; else show the month's highlight!
		var exact []MediaItem
		for _, it := range all {
			diff := it.TakenAt.UTC().Day() - curDay
			if diff >= -4 && diff <= 4 {
				exact = append(exact, it)
			}
		}
		selected := all
		subtitle := fmt.Sprintf("%s %d", now.Format("January"), y)
		if len(exact) > 0 {
			selected = exact
			subtitle = fmt.Sprintf("On this week in %d", y)
		}
		if len(selected) > 24 {
			selected = selected[:24]
		}
		yearsAgo := curYear - y
		title := fmt.Sprintf("%d year ago", yearsAgo)
		if yearsAgo > 1 {
			title = fmt.Sprintf("%d years ago", yearsAgo)
		}
		groups = append(groups, MemoryGroup{
			Key:       fmt.Sprintf("mem-%d-%02d", y, curMonth),
			Title:     title,
			Subtitle:  subtitle,
			YearsAgo:  yearsAgo,
			ItemCount: len(selected),
			Items:     selected,
		})
	}
	return groups, nil
}

// --- Duplicate Finder ---

func (s *Store) ListDuplicates(ctx context.Context, userID int64) ([]DuplicateGroup, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		WITH media AS (
			SELECT
				f.id,
				f.name,
				COALESCE(f.mime_type, ''),
				COALESCE(f.size, 0) AS size,
				COALESCE(m.media_type, CASE WHEN %s THEN 'video' ELSE 'photo' END) AS media_type,
				COALESCE(m.taken_at, f.mod_time) AS eff_taken_at,
				f.mod_time,
				f.generation,
				COALESCE(m.thumb_status, 'pending') AS thumb_status,
				CASE
					WHEN f.hash_value IS NOT NULL AND length(f.hash_value) > 0 THEN 'hash:' || f.hash_value
					ELSE 'ns:' || LOWER(f.name) || ':' || COALESCE(f.size, 0)::TEXT
				END AS dup_key,
				CASE
					WHEN f.hash_value IS NOT NULL AND length(f.hash_value) > 0 THEN 'exact_hash'
					ELSE 'name_size'
				END AS dup_reason
			FROM %s f
			LEFT JOIN %s m ON m.file_id = f.id
			WHERE f.user_id = $1 AND %s AND COALESCE(f.size, 0) > 0
		),
		dups AS (
			SELECT dup_key FROM media GROUP BY dup_key HAVING COUNT(*) > 1 LIMIT 50
		)
		SELECT m.dup_key, m.dup_reason, m.id, m.name, m.mime_type, m.size, m.media_type, m.eff_taken_at, m.mod_time, m.thumb_status, m.generation
		FROM media m
		INNER JOIN dups d ON d.dup_key = m.dup_key
		ORDER BY m.size DESC, m.dup_key, m.eff_taken_at ASC
	`, videoOnlyPredicate, filesTbl, metaTbl, mediaFilePredicate), userID)
	if err != nil {
		return nil, fmt.Errorf("list duplicates: %w", err)
	}
	defer rows.Close()

	byKey := make(map[string]*DuplicateGroup)
	order := make([]string, 0)
	for rows.Next() {
		var key, reason, mt, ts string
		var it MediaItem
		if err := rows.Scan(&key, &reason, &it.FileID, &it.Name, &it.MIMEType, &it.Size, &mt, &it.TakenAt, &it.ModTime, &ts, &it.Generation); err != nil {
			return nil, err
		}
		it.MediaType = MediaType(mt)
		it.ThumbStatus = ThumbStatus(ts)
		grp, ok := byKey[key]
		if !ok {
			grp = &DuplicateGroup{Key: key, Reason: reason, Size: it.Size}
			byKey[key] = grp
			order = append(order, key)
		}
		grp.Items = append(grp.Items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]DuplicateGroup, 0, len(order))
	for _, k := range order {
		g := byKey[k]
		if len(g.Items) < 2 {
			continue
		}
		g.SavingsBytes = g.Size * int64(len(g.Items)-1)
		out = append(out, *g)
	}
	return out, nil
}

// --- Smart HTTP Handlers ---

func (h *HTTPHandler) handleSuggestedAlbums(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	items, err := h.store.SuggestedAlbums(r.Context(), userID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "suggestions_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *HTTPHandler) handleAcceptSuggestion(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	var body struct {
		Title       string      `json:"title"`
		Description string      `json:"description"`
		FileIDs     []uuid.UUID `json:"fileIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	album, err := h.store.CreateAlbum(r.Context(), userID, body.Title, body.Description)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "create_album_error", err.Error())
		return
	}
	if _, err := h.store.AddFilesToAlbum(r.Context(), userID, album.ID, body.FileIDs); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "add_album_items_error", err.Error())
		return
	}
	updated, err := h.store.GetAlbum(r.Context(), userID, album.ID)
	if err != nil {
		writeJSON(w, http.StatusCreated, album)
		return
	}
	writeJSON(w, http.StatusCreated, updated)
}

func (h *HTTPHandler) handleDismissSuggestion(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	var body struct {
		ClusterKey string `json:"clusterKey"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.ClusterKey) == "" {
		writeJSONError(w, http.StatusBadRequest, "invalid_cluster_key", "Cluster key is required.")
		return
	}
	if err := h.store.DismissSuggestion(r.Context(), userID, body.ClusterKey); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "dismiss_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *HTTPHandler) handleListPlaces(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	places, err := h.store.ListPlaces(r.Context(), userID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "places_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": places})
}

func (h *HTTPHandler) handleListMapPins(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	pins, err := h.store.ListMapPins(r.Context(), userID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "map_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": pins})
}

func (h *HTTPHandler) handleListCameras(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	cameras, err := h.store.ListCameras(r.Context(), userID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "cameras_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": cameras})
}

func (h *HTTPHandler) handleListMemories(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	memories, err := h.store.ListMemories(r.Context(), userID, time.Now().UTC())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "memories_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": memories})
}

func (h *HTTPHandler) handleListDuplicates(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	dups, err := h.store.ListDuplicates(r.Context(), userID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "duplicates_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": dups})
}

func (h *HTTPHandler) handleSetArchive(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	var body struct {
		FileIDs  []uuid.UUID `json:"fileIds"`
		Archived bool        `json:"archived"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	updated, err := h.store.SetArchived(r.Context(), userID, body.FileIDs, body.Archived)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "archive_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated})
}

// --- Pre-Upload Anti-Duplicate Check ---

type UploadCheckCandidate struct {
	ClientIndex int    `json:"index"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
}

type UploadDuplicateMatch struct {
	ClientIndex    int       `json:"index"`
	Name           string    `json:"name"`
	Size           int64     `json:"size"`
	ExistingFileID uuid.UUID `json:"existingFileId"`
	ExistingName   string    `json:"existingName"`
	ExistingDate   time.Time `json:"existingDate"`
}

func (s *Store) CheckUploadDuplicates(ctx context.Context, userID int64, candidates []UploadCheckCandidate) ([]UploadDuplicateMatch, error) {
	if len(candidates) == 0 {
		return []UploadDuplicateMatch{}, nil
	}
	filesTbl := s.tbl("files")

	// Collect distinct positive sizes to narrow DB query with index/fast scan.
	sizeSet := make(map[int64]struct{}, len(candidates))
	sizes := make([]int64, 0, len(candidates))
	for _, c := range candidates {
		if c.Size > 0 {
			if _, ok := sizeSet[c.Size]; !ok {
				sizeSet[c.Size] = struct{}{}
				sizes = append(sizes, c.Size)
			}
		}
	}
	if len(sizes) == 0 {
		return []UploadDuplicateMatch{}, nil
	}

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT id, name, COALESCE(size, 0), mod_time
		FROM %s
		WHERE user_id = $1
			AND status = 'active'
			AND kind = 'file'
			AND size = ANY($2)
	`, filesTbl), userID, sizes)
	if err != nil {
		return nil, fmt.Errorf("check upload duplicates: %w", err)
	}
	defer rows.Close()

	type existingInfo struct {
		id      uuid.UUID
		name    string
		modTime time.Time
	}
	// Map by "lower(name)|size" AND by "normalizedBaseName|size" (catches "IMG_01 (1).JPG" vs "IMG_01.JPG")
	byNameSize := make(map[string]existingInfo)
	for rows.Next() {
		var id uuid.UUID
		var name string
		var sz int64
		var mod time.Time
		if err := rows.Scan(&id, &name, &sz, &mod); err != nil {
			return nil, err
		}
		key := fmt.Sprintf("%s|%d", strings.ToLower(strings.TrimSpace(name)), sz)
		if _, exists := byNameSize[key]; !exists {
			byNameSize[key] = existingInfo{id: id, name: name, modTime: mod}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	matches := make([]UploadDuplicateMatch, 0)
	for _, c := range candidates {
		key := fmt.Sprintf("%s|%d", strings.ToLower(strings.TrimSpace(c.Name)), c.Size)
		if existing, ok := byNameSize[key]; ok {
			matches = append(matches, UploadDuplicateMatch{
				ClientIndex:    c.ClientIndex,
				Name:           c.Name,
				Size:           c.Size,
				ExistingFileID: existing.id,
				ExistingName:   existing.name,
				ExistingDate:   existing.modTime,
			})
		}
	}
	return matches, nil
}

func (h *HTTPHandler) handleCheckUploadDuplicates(w http.ResponseWriter, r *http.Request) {
	userID := userIDFromRequest(r)
	var body struct {
		Files []UploadCheckCandidate `json:"files"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid request body.")
		return
	}
	if len(body.Files) > 10000 {
		writeJSONError(w, http.StatusBadRequest, "too_many_files", "Too many files in one check (max 10,000).")
		return
	}
	matches, err := h.store.CheckUploadDuplicates(r.Context(), userID, body.Files)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "duplicate_check_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"duplicates": matches})
}
