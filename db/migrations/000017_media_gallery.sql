-- +goose Up

-- Media gallery metadata sidecar table. Keeps upstream `files` untouched for
-- clean upstream rebases while powering Immich-style timelines, aspect ratios,
-- EXIF dates, and video poster thumbnails.
CREATE TABLE /* TEMPLATE: schema */file_media_metadata (
    file_id UUID PRIMARY KEY REFERENCES /* TEMPLATE: schema */files(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES /* TEMPLATE: schema */users(user_id) ON DELETE CASCADE,
    media_type TEXT NOT NULL CHECK (media_type IN ('photo', 'video')),
    taken_at TIMESTAMPTZ NOT NULL,
    width INTEGER CHECK (width IS NULL OR width > 0),
    height INTEGER CHECK (height IS NULL OR height > 0),
    duration_ms INTEGER CHECK (duration_ms IS NULL OR duration_ms >= 0),
    camera_make TEXT,
    camera_model TEXT,
    thumb_status TEXT NOT NULL DEFAULT 'pending' CHECK (thumb_status IN ('pending', 'ready', 'failed', 'skipped')),
    thumb_error TEXT,
    indexed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX file_media_metadata_timeline_idx
    ON /* TEMPLATE: schema */file_media_metadata (user_id, taken_at DESC, file_id DESC);

CREATE INDEX file_media_metadata_pending_idx
    ON /* TEMPLATE: schema */file_media_metadata (user_id, created_at ASC)
    WHERE thumb_status = 'pending';

CREATE TABLE /* TEMPLATE: schema */gallery_albums (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id BIGINT NOT NULL REFERENCES /* TEMPLATE: schema */users(user_id) ON DELETE CASCADE,
    title TEXT NOT NULL CHECK (length(btrim(title)) > 0),
    description TEXT NOT NULL DEFAULT '',
    cover_file_id UUID REFERENCES /* TEMPLATE: schema */files(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX gallery_albums_user_idx
    ON /* TEMPLATE: schema */gallery_albums (user_id, updated_at DESC, id DESC);

CREATE TABLE /* TEMPLATE: schema */gallery_album_files (
    album_id UUID NOT NULL REFERENCES /* TEMPLATE: schema */gallery_albums(id) ON DELETE CASCADE,
    file_id UUID NOT NULL REFERENCES /* TEMPLATE: schema */files(id) ON DELETE CASCADE,
    added_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (album_id, file_id)
);

CREATE INDEX gallery_album_files_file_idx
    ON /* TEMPLATE: schema */gallery_album_files (file_id);

-- Deduplication ledger for importing historical media from legacy Telegram
-- groups, supergroups, channels, or Saved Messages without creating duplicates.
CREATE TABLE /* TEMPLATE: schema */gallery_imported_messages (
    user_id BIGINT NOT NULL REFERENCES /* TEMPLATE: schema */users(user_id) ON DELETE CASCADE,
    source_chat_id BIGINT NOT NULL,
    source_chat_type TEXT NOT NULL CHECK (source_chat_type IN ('chat', 'channel', 'supergroup', 'saved')),
    source_message_id BIGINT NOT NULL,
    file_id UUID REFERENCES /* TEMPLATE: schema */files(id) ON DELETE SET NULL,
    source_date TIMESTAMPTZ NOT NULL,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, source_chat_id, source_message_id)
);

CREATE INDEX gallery_imported_messages_file_idx
    ON /* TEMPLATE: schema */gallery_imported_messages (file_id)
    WHERE file_id IS NOT NULL;

-- +goose Down

DROP TABLE IF EXISTS /* TEMPLATE: schema */gallery_imported_messages;
DROP TABLE IF EXISTS /* TEMPLATE: schema */gallery_album_files;
DROP TABLE IF EXISTS /* TEMPLATE: schema */gallery_albums;
DROP TABLE IF EXISTS /* TEMPLATE: schema */file_media_metadata;
