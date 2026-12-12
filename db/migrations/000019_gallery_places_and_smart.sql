-- +goose Up

ALTER TABLE /* TEMPLATE: schema */file_media_metadata
    ADD COLUMN IF NOT EXISTS latitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS longitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS location_city TEXT,
    ADD COLUMN IF NOT EXISTS location_region TEXT,
    ADD COLUMN IF NOT EXISTS location_country TEXT,
    ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS file_media_metadata_places_idx
    ON /* TEMPLATE: schema */file_media_metadata (user_id, location_city, location_country)
    WHERE location_city IS NOT NULL;

CREATE INDEX IF NOT EXISTS file_media_metadata_geo_idx
    ON /* TEMPLATE: schema */file_media_metadata (user_id, taken_at DESC)
    WHERE latitude IS NOT NULL AND longitude IS NOT NULL;

CREATE INDEX IF NOT EXISTS file_media_metadata_archived_idx
    ON /* TEMPLATE: schema */file_media_metadata (user_id, archived, taken_at DESC);

CREATE TABLE IF NOT EXISTS /* TEMPLATE: schema */gallery_dismissed_suggestions (
    user_id BIGINT NOT NULL REFERENCES /* TEMPLATE: schema */users(user_id) ON DELETE CASCADE,
    cluster_key TEXT NOT NULL,
    dismissed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, cluster_key)
);

-- +goose Down

DROP TABLE IF EXISTS /* TEMPLATE: schema */gallery_dismissed_suggestions;
DROP INDEX IF EXISTS /* TEMPLATE: schema */file_media_metadata_archived_idx;
DROP INDEX IF EXISTS /* TEMPLATE: schema */file_media_metadata_geo_idx;
DROP INDEX IF EXISTS /* TEMPLATE: schema */file_media_metadata_places_idx;

ALTER TABLE /* TEMPLATE: schema */file_media_metadata
    DROP COLUMN IF EXISTS archived,
    DROP COLUMN IF EXISTS location_country,
    DROP COLUMN IF EXISTS location_region,
    DROP COLUMN IF EXISTS location_city,
    DROP COLUMN IF EXISTS longitude,
    DROP COLUMN IF EXISTS latitude;
