package gallery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound     = errors.New("gallery resource not found")
	ErrInvalidInput = errors.New("invalid gallery input")
)

type Store struct {
	pool   *pgxpool.Pool
	schema string
}

func NewStore(pool *pgxpool.Pool, schema string) *Store {
	schema = strings.TrimSpace(schema)
	if schema == "" {
		schema = "teldrive"
	}
	return &Store{pool: pool, schema: schema}
}

func (s *Store) tbl(name string) string {
	return pgx.Identifier{s.schema, name}.Sanitize()
}

type timelineCursor struct {
	TakenAt time.Time `json:"t"`
	FileID  uuid.UUID `json:"id"`
}

func encodeCursor(t time.Time, id uuid.UUID) string {
	b, _ := json.Marshal(timelineCursor{TakenAt: t.UTC(), FileID: id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(raw string) (*timelineCursor, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, ErrInvalidInput
	}
	var c timelineCursor
	if err := json.Unmarshal(b, &c); err != nil || c.FileID == uuid.Nil {
		return nil, ErrInvalidInput
	}
	return &c, nil
}

const mediaFilePredicate = `(
	f.kind = 'file'
	AND f.status = 'active'
	AND (
		(COALESCE(f.mime_type, '') ILIKE 'image/%' AND LOWER(COALESCE(f.mime_type, '')) <> 'image/svg+xml')
		OR COALESCE(f.mime_type, '') ILIKE 'video/%'
		OR f.name ~* '\.(jpe?g|png|webp|gif|heic|heif|avif|bmp|mp4|m4v|mov|webm|mkv|avi|3gp|mts)$'
	)
)`

const photoOnlyPredicate = `(
	(COALESCE(f.mime_type, '') ILIKE 'image/%' AND LOWER(COALESCE(f.mime_type, '')) <> 'image/svg+xml')
	OR f.name ~* '\.(jpe?g|png|webp|gif|heic|heif|avif|bmp)$'
)`

const videoOnlyPredicate = `(
	COALESCE(f.mime_type, '') ILIKE 'video/%'
	OR f.name ~* '\.(mp4|m4v|mov|webm|mkv|avi|3gp|mts)$'
)`

func (s *Store) Timeline(ctx context.Context, userID int64, q TimelineQuery) (TimelineResponse, error) {
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	cursor, err := decodeCursor(q.Cursor)
	if err != nil {
		return TimelineResponse{}, err
	}

	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")
	bmTbl := s.tbl("file_bookmarks")
	albumFilesTbl := s.tbl("gallery_album_files")

	args := []any{userID}
	argIdx := 2
	where := []string{
		"f.user_id = $1",
		mediaFilePredicate,
	}
	joins := fmt.Sprintf(`
		LEFT JOIN %s m ON m.file_id = f.id
		LEFT JOIN %s b ON b.file_id = f.id AND b.user_id = f.user_id
	`, metaTbl, bmTbl)

	if q.AlbumID != nil {
		joins += fmt.Sprintf(" INNER JOIN %s af ON af.file_id = f.id AND af.album_id = $%d", albumFilesTbl, argIdx)
		args = append(args, *q.AlbumID)
		argIdx++
	}

	switch strings.ToLower(strings.TrimSpace(q.MediaType)) {
	case "photo":
		where = append(where, fmt.Sprintf("(m.media_type = 'photo' OR (m.file_id IS NULL AND %s))", photoOnlyPredicate))
	case "video":
		where = append(where, fmt.Sprintf("(m.media_type = 'video' OR (m.file_id IS NULL AND %s))", videoOnlyPredicate))
	}

	if q.Bookmarked {
		where = append(where, "b.file_id IS NOT NULL")
	}

	if q.Archived {
		where = append(where, "COALESCE(m.archived, FALSE) = TRUE")
	} else if q.AlbumID == nil {
		where = append(where, "COALESCE(m.archived, FALSE) = FALSE")
	}

	if place := strings.TrimSpace(q.Place); place != "" {
		where = append(where, fmt.Sprintf("LOWER(COALESCE(m.location_city, '')) = LOWER($%d)", argIdx))
		args = append(args, place)
		argIdx++
	}

	if camera := strings.TrimSpace(q.Camera); camera != "" {
		where = append(where, fmt.Sprintf("LOWER(COALESCE(m.camera_model, '')) = LOWER($%d)", argIdx))
		args = append(args, camera)
		argIdx++
	}

	if bucket := strings.TrimSpace(q.Bucket); bucket != "" {
		start, err := time.Parse("2006-01", bucket)
		if err != nil {
			return TimelineResponse{}, ErrInvalidInput
		}
		end := start.AddDate(0, 1, 0)
		where = append(where, fmt.Sprintf("COALESCE(m.taken_at, f.mod_time) >= $%d AND COALESCE(m.taken_at, f.mod_time) < $%d", argIdx, argIdx+1))
		args = append(args, start.UTC(), end.UTC())
		argIdx += 2
	}

	if search := strings.TrimSpace(q.Search); search != "" {
		where = append(where, fmt.Sprintf("f.name ILIKE $%d", argIdx))
		args = append(args, "%"+search+"%")
		argIdx++
	}

	if cursor != nil {
		where = append(where, fmt.Sprintf(
			"(COALESCE(m.taken_at, f.mod_time), f.id) < ($%d, $%d)",
			argIdx, argIdx+1,
		))
		args = append(args, cursor.TakenAt.UTC(), cursor.FileID)
		argIdx += 2
	}

	args = append(args, limit+1)
	querySQL := fmt.Sprintf(`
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
		%s
		WHERE %s
		ORDER BY eff_taken_at DESC, f.id DESC
		LIMIT $%d
	`, videoOnlyPredicate, filesTbl, joins, strings.Join(where, " AND "), argIdx)

	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return TimelineResponse{}, fmt.Errorf("query gallery timeline: %w", err)
	}
	defer rows.Close()

	items := make([]MediaItem, 0, limit)
	for rows.Next() {
		var item MediaItem
		var mediaTypeStr, thumbStatusStr string
		if err := rows.Scan(
			&item.FileID, &item.Name, &item.MIMEType, &item.Size,
			&mediaTypeStr, &item.TakenAt, &item.ModTime,
			&item.Width, &item.Height, &item.DurationMs,
			&item.CameraMake, &item.CameraModel,
			&item.Latitude, &item.Longitude,
			&item.LocationCity, &item.LocationRegion, &item.LocationCountry,
			&item.Archived,
			&item.Bookmarked, &thumbStatusStr, &item.Generation,
		); err != nil {
			return TimelineResponse{}, fmt.Errorf("scan gallery item: %w", err)
		}
		item.MediaType = MediaType(mediaTypeStr)
		item.ThumbStatus = ThumbStatus(thumbStatusStr)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return TimelineResponse{}, fmt.Errorf("iterate gallery timeline: %w", err)
	}

	resp := TimelineResponse{Items: items}
	if len(items) > limit {
		resp.Items = items[:limit]
		last := resp.Items[len(resp.Items)-1]
		resp.NextCursor = encodeCursor(last.TakenAt, last.FileID)
	}
	return resp, nil
}

func (s *Store) Buckets(ctx context.Context, userID int64, mediaType string, bookmarked bool, albumID *uuid.UUID) ([]TimeBucket, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")
	bmTbl := s.tbl("file_bookmarks")
	albumFilesTbl := s.tbl("gallery_album_files")

	args := []any{userID}
	argIdx := 2
	where := []string{"f.user_id = $1", mediaFilePredicate}
	joins := fmt.Sprintf(`
		LEFT JOIN %s m ON m.file_id = f.id
		LEFT JOIN %s b ON b.file_id = f.id AND b.user_id = f.user_id
	`, metaTbl, bmTbl)

	if albumID != nil {
		joins += fmt.Sprintf(" INNER JOIN %s af ON af.file_id = f.id AND af.album_id = $%d", albumFilesTbl, argIdx)
		args = append(args, *albumID)
		argIdx++
	}
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "photo":
		where = append(where, fmt.Sprintf("(m.media_type = 'photo' OR (m.file_id IS NULL AND %s))", photoOnlyPredicate))
	case "video":
		where = append(where, fmt.Sprintf("(m.media_type = 'video' OR (m.file_id IS NULL AND %s))", videoOnlyPredicate))
	}
	if bookmarked {
		where = append(where, "b.file_id IS NOT NULL")
	}

	querySQL := fmt.Sprintf(`
		SELECT
			to_char(date_trunc('month', COALESCE(m.taken_at, f.mod_time) AT TIME ZONE 'UTC'), 'YYYY-MM') AS bucket,
			EXTRACT(YEAR FROM COALESCE(m.taken_at, f.mod_time) AT TIME ZONE 'UTC')::INT AS yr,
			EXTRACT(MONTH FROM COALESCE(m.taken_at, f.mod_time) AT TIME ZONE 'UTC')::INT AS mo,
			COUNT(*)::BIGINT
		FROM %s f
		%s
		WHERE %s
		GROUP BY 1, 2, 3
		ORDER BY 2 DESC, 3 DESC
	`, filesTbl, joins, strings.Join(where, " AND "))

	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, fmt.Errorf("query gallery buckets: %w", err)
	}
	defer rows.Close()

	buckets := make([]TimeBucket, 0)
	for rows.Next() {
		var b TimeBucket
		if err := rows.Scan(&b.Bucket, &b.Year, &b.Month, &b.Count); err != nil {
			return nil, fmt.Errorf("scan gallery bucket: %w", err)
		}
		buckets = append(buckets, b)
	}
	return buckets, rows.Err()
}

func (s *Store) Stats(ctx context.Context, userID int64, ffmpegReady bool) (GalleryStats, error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")
	albumsTbl := s.tbl("gallery_albums")

	var stats GalleryStats
	stats.FFmpegReady = ffmpegReady

	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT
			COUNT(*) FILTER (WHERE COALESCE(m.media_type, CASE WHEN %s THEN 'video' ELSE 'photo' END) = 'photo')::BIGINT,
			COUNT(*) FILTER (WHERE COALESCE(m.media_type, CASE WHEN %s THEN 'video' ELSE 'photo' END) = 'video')::BIGINT,
			COUNT(*) FILTER (WHERE m.file_id IS NULL OR m.thumb_status = 'pending')::BIGINT
		FROM %s f
		LEFT JOIN %s m ON m.file_id = f.id
		WHERE f.user_id = $1 AND %s
	`, videoOnlyPredicate, videoOnlyPredicate, filesTbl, metaTbl, mediaFilePredicate), userID).Scan(
		&stats.TotalPhotos, &stats.TotalVideos, &stats.PendingIndex,
	)
	if err != nil {
		return GalleryStats{}, fmt.Errorf("query gallery media stats: %w", err)
	}

	err = s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT COUNT(*)::BIGINT FROM %s WHERE user_id = $1
	`, albumsTbl), userID).Scan(&stats.TotalAlbums)
	if err != nil {
		return GalleryStats{}, fmt.Errorf("query gallery album stats: %w", err)
	}
	return stats, nil
}

// SeedMissingMetadata creates pending metadata rows for active media files
// that haven't been indexed yet (e.g., uploaded via standard Teldrive UI/rclone).
func (s *Store) SeedMissingMetadata(ctx context.Context, userID int64, limit int) (int64, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	args := []any{limit}
	userFilter := ""
	if userID > 0 {
		userFilter = "AND f.user_id = $2"
		args = append(args, userID)
	}

	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (file_id, user_id, media_type, taken_at, thumb_status)
		SELECT
			f.id,
			f.user_id,
			CASE WHEN %s THEN 'video' ELSE 'photo' END,
			f.mod_time,
			'pending'
		FROM %s f
		LEFT JOIN %s m ON m.file_id = f.id
		WHERE m.file_id IS NULL
			AND %s
			%s
		ORDER BY f.created_at DESC
		LIMIT $1
		ON CONFLICT (file_id) DO NOTHING
	`, metaTbl, videoOnlyPredicate, filesTbl, metaTbl, mediaFilePredicate, userFilter), args...)
	if err != nil {
		return 0, fmt.Errorf("seed missing media metadata: %w", err)
	}
	return tag.RowsAffected(), nil
}

type PendingMediaJob struct {
	FileID    uuid.UUID
	UserID    int64
	Name      string
	MIMEType  string
	Size      int64
	MediaType MediaType
	ModTime   time.Time
}

func (s *Store) NextPendingMedia(ctx context.Context, limit int) ([]PendingMediaJob, error) {
	if limit <= 0 {
		limit = 10
	}
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT m.file_id, m.user_id, f.name, COALESCE(f.mime_type, ''), COALESCE(f.size, 0), m.media_type, f.mod_time
		FROM %s m
		INNER JOIN %s f ON f.id = m.file_id
		WHERE m.thumb_status = 'pending'
			AND f.status = 'active'
			AND f.kind = 'file'
		ORDER BY (m.media_type = 'photo') DESC, m.created_at DESC
		LIMIT $1
	`, metaTbl, filesTbl), limit)
	if err != nil {
		return nil, fmt.Errorf("query pending media metadata: %w", err)
	}
	defer rows.Close()

	var jobs []PendingMediaJob
	for rows.Next() {
		var j PendingMediaJob
		var mt string
		if err := rows.Scan(&j.FileID, &j.UserID, &j.Name, &j.MIMEType, &j.Size, &mt, &j.ModTime); err != nil {
			return nil, err
		}
		j.MediaType = MediaType(mt)
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

type MetadataUpdate struct {
	FileID          uuid.UUID
	UserID          int64
	MediaType       MediaType
	TakenAt         *time.Time
	Width           *int
	Height          *int
	DurationMs      *int
	CameraMake      *string
	CameraModel     *string
	Latitude        *float64
	Longitude       *float64
	LocationCity    *string
	LocationRegion  *string
	LocationCountry *string
	ThumbStatus     ThumbStatus
	ThumbError      *string
}

func (s *Store) UpsertMetadata(ctx context.Context, u MetadataUpdate) error {
	metaTbl := s.tbl("file_media_metadata")
	taken := time.Now().UTC()
	if u.TakenAt != nil {
		taken = u.TakenAt.UTC()
	}
	_, err := s.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (
			file_id, user_id, media_type, taken_at, width, height, duration_ms,
			camera_make, camera_model, latitude, longitude, location_city, location_region, location_country,
			thumb_status, thumb_error, indexed_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, now(), now())
		ON CONFLICT (file_id) DO UPDATE SET
			taken_at = CASE WHEN $17 THEN EXCLUDED.taken_at ELSE %s.taken_at END,
			width = COALESCE(EXCLUDED.width, %s.width),
			height = COALESCE(EXCLUDED.height, %s.height),
			duration_ms = COALESCE(EXCLUDED.duration_ms, %s.duration_ms),
			camera_make = COALESCE(EXCLUDED.camera_make, %s.camera_make),
			camera_model = COALESCE(EXCLUDED.camera_model, %s.camera_model),
			latitude = COALESCE(EXCLUDED.latitude, %s.latitude),
			longitude = COALESCE(EXCLUDED.longitude, %s.longitude),
			location_city = COALESCE(EXCLUDED.location_city, %s.location_city),
			location_region = COALESCE(EXCLUDED.location_region, %s.location_region),
			location_country = COALESCE(EXCLUDED.location_country, %s.location_country),
			thumb_status = EXCLUDED.thumb_status,
			thumb_error = EXCLUDED.thumb_error,
			indexed_at = now(),
			updated_at = now()
	`, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl, metaTbl),
		u.FileID, u.UserID, string(u.MediaType), taken, u.Width, u.Height, u.DurationMs,
		u.CameraMake, u.CameraModel, u.Latitude, u.Longitude, u.LocationCity, u.LocationRegion, u.LocationCountry,
		string(u.ThumbStatus), u.ThumbError, u.TakenAt != nil,
	)
	return err
}

func (s *Store) RescanMetadata(ctx context.Context, userID int64) (int64, error) {
	metaTbl := s.tbl("file_media_metadata")
	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE %s
		SET thumb_status = 'pending', updated_at = now()
		WHERE user_id = $1 AND latitude IS NULL
	`, metaTbl), userID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *Store) SetArchived(ctx context.Context, userID int64, fileIDs []uuid.UUID, archived bool) (int64, error) {
	if len(fileIDs) == 0 {
		return 0, nil
	}
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	// Ensure metadata rows exist for any selected files first.
	_, err := s.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (file_id, user_id, media_type, taken_at, thumb_status, archived)
		SELECT
			f.id,
			f.user_id,
			CASE WHEN %s THEN 'video' ELSE 'photo' END,
			f.mod_time,
			'pending',
			$3
		FROM %s f
		WHERE f.user_id = $1 AND f.id = ANY($2) AND f.status = 'active' AND f.kind = 'file'
		ON CONFLICT (file_id) DO UPDATE SET
			archived = $3,
			updated_at = now()
	`, metaTbl, videoOnlyPredicate, filesTbl), userID, fileIDs, archived)
	if err != nil {
		return 0, err
	}
	return int64(len(fileIDs)), nil
}

func (s *Store) GetFileMetaForThumb(ctx context.Context, userID int64, fileID uuid.UUID) (name string, mimeType string, mediaType MediaType, generation int64, err error) {
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")
	var mt string
	err = s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT
			f.name,
			COALESCE(f.mime_type, ''),
			COALESCE(m.media_type, CASE WHEN %s THEN 'video' ELSE 'photo' END),
			f.generation
		FROM %s f
		LEFT JOIN %s m ON m.file_id = f.id
		WHERE f.id = $1 AND f.user_id = $2 AND f.status = 'active' AND f.kind = 'file'
	`, videoOnlyPredicate, filesTbl, metaTbl), fileID, userID).Scan(&name, &mimeType, &mt, &generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", 0, ErrNotFound
	}
	return name, mimeType, MediaType(mt), generation, err
}

// --- Albums ---

func (s *Store) ListAlbums(ctx context.Context, userID int64) ([]Album, error) {
	albumsTbl := s.tbl("gallery_albums")
	afTbl := s.tbl("gallery_album_files")
	filesTbl := s.tbl("files")
	metaTbl := s.tbl("file_media_metadata")

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT
			a.id,
			a.title,
			a.description,
			COALESCE(a.cover_file_id, latest.file_id) AS eff_cover_id,
			COALESCE(cf.name, ''),
			COALESCE(cm.media_type, CASE WHEN cf.id IS NOT NULL AND (COALESCE(cf.mime_type,'') ILIKE 'video/%%') THEN 'video' ELSE 'photo' END),
			COALESCE(agg.cnt, 0)::BIGINT,
			agg.earliest_at,
			agg.latest_at,
			a.created_at,
			a.updated_at
		FROM %s a
		LEFT JOIN LATERAL (
			SELECT
				COUNT(*)::BIGINT AS cnt,
				MIN(COALESCE(m.taken_at, f.mod_time)) AS earliest_at,
				MAX(COALESCE(m.taken_at, f.mod_time)) AS latest_at
			FROM %s af
			INNER JOIN %s f ON f.id = af.file_id AND f.status = 'active'
			LEFT JOIN %s m ON m.file_id = f.id
			WHERE af.album_id = a.id
		) agg ON TRUE
		LEFT JOIN LATERAL (
			SELECT af.file_id
			FROM %s af
			INNER JOIN %s f ON f.id = af.file_id AND f.status = 'active'
			LEFT JOIN %s m ON m.file_id = f.id
			WHERE af.album_id = a.id
			ORDER BY COALESCE(m.taken_at, f.mod_time) DESC, af.added_at DESC
			LIMIT 1
		) latest ON TRUE
		LEFT JOIN %s cf ON cf.id = COALESCE(a.cover_file_id, latest.file_id) AND cf.status = 'active'
		LEFT JOIN %s cm ON cm.file_id = cf.id
		WHERE a.user_id = $1
		ORDER BY a.updated_at DESC, a.id DESC
	`, albumsTbl, afTbl, filesTbl, metaTbl, afTbl, filesTbl, metaTbl, filesTbl, metaTbl), userID)
	if err != nil {
		return nil, fmt.Errorf("list albums: %w", err)
	}
	defer rows.Close()

	albums := make([]Album, 0)
	for rows.Next() {
		var al Album
		var coverType string
		if err := rows.Scan(
			&al.ID, &al.Title, &al.Description, &al.CoverFileID, &al.CoverName, &coverType,
			&al.ItemCount, &al.EarliestAt, &al.LatestAt, &al.CreatedAt, &al.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if al.CoverFileID != nil {
			al.CoverType = MediaType(coverType)
		}
		albums = append(albums, al)
	}
	return albums, rows.Err()
}

func (s *Store) GetAlbum(ctx context.Context, userID int64, albumID uuid.UUID) (Album, error) {
	albums, err := s.ListAlbums(ctx, userID)
	if err != nil {
		return Album{}, err
	}
	for _, a := range albums {
		if a.ID == albumID {
			return a, nil
		}
	}
	return Album{}, ErrNotFound
}

func (s *Store) CreateAlbum(ctx context.Context, userID int64, title, description string) (Album, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Album{}, ErrInvalidInput
	}
	albumsTbl := s.tbl("gallery_albums")
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO %s (user_id, title, description)
		VALUES ($1, $2, $3)
		RETURNING id
	`, albumsTbl), userID, title, strings.TrimSpace(description)).Scan(&id)
	if err != nil {
		return Album{}, fmt.Errorf("create album: %w", err)
	}
	return s.GetAlbum(ctx, userID, id)
}

func (s *Store) EnsureAlbumByTitle(ctx context.Context, userID int64, title string) (Album, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Album{}, ErrInvalidInput
	}
	albumsTbl := s.tbl("gallery_albums")
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT id FROM %s WHERE user_id = $1 AND LOWER(title) = LOWER($2) LIMIT 1
	`, albumsTbl), userID, title).Scan(&id)
	if err == nil {
		return s.GetAlbum(ctx, userID, id)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Album{}, err
	}
	return s.CreateAlbum(ctx, userID, title, "Imported from Telegram")
}

func (s *Store) UpdateAlbum(ctx context.Context, userID int64, albumID uuid.UUID, title, description *string, coverFileID *uuid.UUID) (Album, error) {
	albumsTbl := s.tbl("gallery_albums")
	var exists bool
	if err := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE id = $1 AND user_id = $2)`, albumsTbl), albumID, userID).Scan(&exists); err != nil {
		return Album{}, err
	}
	if !exists {
		return Album{}, ErrNotFound
	}
	if title != nil {
		trimmed := strings.TrimSpace(*title)
		if trimmed == "" {
			return Album{}, ErrInvalidInput
		}
		if _, err := s.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET title = $1, updated_at = now() WHERE id = $2 AND user_id = $3`, albumsTbl), trimmed, albumID, userID); err != nil {
			return Album{}, err
		}
	}
	if description != nil {
		if _, err := s.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET description = $1, updated_at = now() WHERE id = $2 AND user_id = $3`, albumsTbl), strings.TrimSpace(*description), albumID, userID); err != nil {
			return Album{}, err
		}
	}
	if coverFileID != nil {
		if _, err := s.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET cover_file_id = $1, updated_at = now() WHERE id = $2 AND user_id = $3`, albumsTbl), *coverFileID, albumID, userID); err != nil {
			return Album{}, err
		}
	}
	return s.GetAlbum(ctx, userID, albumID)
}

func (s *Store) DeleteAlbum(ctx context.Context, userID int64, albumID uuid.UUID) error {
	albumsTbl := s.tbl("gallery_albums")
	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id = $1 AND user_id = $2`, albumsTbl), albumID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) AddFilesToAlbum(ctx context.Context, userID int64, albumID uuid.UUID, fileIDs []uuid.UUID) (int64, error) {
	if len(fileIDs) == 0 {
		return 0, nil
	}
	albumsTbl := s.tbl("gallery_albums")
	afTbl := s.tbl("gallery_album_files")
	filesTbl := s.tbl("files")

	var owns bool
	if err := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE id = $1 AND user_id = $2)`, albumsTbl), albumID, userID).Scan(&owns); err != nil {
		return 0, err
	}
	if !owns {
		return 0, ErrNotFound
	}

	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (album_id, file_id)
		SELECT $1, f.id
		FROM %s f
		WHERE f.user_id = $2 AND f.id = ANY($3) AND f.status = 'active' AND f.kind = 'file'
		ON CONFLICT (album_id, file_id) DO NOTHING
	`, afTbl, filesTbl), albumID, userID, fileIDs)
	if err != nil {
		return 0, fmt.Errorf("add files to album: %w", err)
	}
	_, _ = s.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET updated_at = now() WHERE id = $1`, albumsTbl), albumID)
	return tag.RowsAffected(), nil
}

func (s *Store) RemoveFilesFromAlbum(ctx context.Context, userID int64, albumID uuid.UUID, fileIDs []uuid.UUID) (int64, error) {
	if len(fileIDs) == 0 {
		return 0, nil
	}
	albumsTbl := s.tbl("gallery_albums")
	afTbl := s.tbl("gallery_album_files")

	var owns bool
	if err := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE id = $1 AND user_id = $2)`, albumsTbl), albumID, userID).Scan(&owns); err != nil {
		return 0, err
	}
	if !owns {
		return 0, ErrNotFound
	}

	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`
		DELETE FROM %s WHERE album_id = $1 AND file_id = ANY($2)
	`, afTbl), albumID, fileIDs)
	if err != nil {
		return 0, err
	}
	_, _ = s.pool.Exec(ctx, fmt.Sprintf(`UPDATE %s SET updated_at = now() WHERE id = $1`, albumsTbl), albumID)
	return tag.RowsAffected(), nil
}

// --- Legacy Import Tracking ---

func (s *Store) ImportedCountsByChat(ctx context.Context, userID int64) (map[int64]int64, error) {
	impTbl := s.tbl("gallery_imported_messages")
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT source_chat_id, COUNT(*)::BIGINT
		FROM %s
		WHERE user_id = $1
		GROUP BY source_chat_id
	`, impTbl), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]int64)
	for rows.Next() {
		var chatID, cnt int64
		if err := rows.Scan(&chatID, &cnt); err != nil {
			return nil, err
		}
		out[chatID] = cnt
	}
	return out, rows.Err()
}

func (s *Store) IsMessageImported(ctx context.Context, userID, chatID, messageID int64) (bool, error) {
	impTbl := s.tbl("gallery_imported_messages")
	var exists bool
	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT EXISTS(
			SELECT 1 FROM %s WHERE user_id = $1 AND source_chat_id = $2 AND source_message_id = $3
		)
	`, impTbl), userID, chatID, messageID).Scan(&exists)
	return exists, err
}

func (s *Store) RecordImportedMessage(ctx context.Context, tx pgx.Tx, userID, chatID int64, chatType string, messageID int64, fileID uuid.UUID, sourceDate time.Time) error {
	impTbl := s.tbl("gallery_imported_messages")
	_, err := tx.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (user_id, source_chat_id, source_chat_type, source_message_id, file_id, source_date)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, source_chat_id, source_message_id) DO NOTHING
	`, impTbl), userID, chatID, chatType, messageID, fileID, sourceDate.UTC())
	return err
}
