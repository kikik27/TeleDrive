-- +goose Up

CREATE TABLE /* TEMPLATE: schema */gallery_album_shares (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    album_id UUID NOT NULL REFERENCES /* TEMPLATE: schema */gallery_albums(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES /* TEMPLATE: schema */users(user_id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    password_hash TEXT,
    allow_download BOOLEAN NOT NULL DEFAULT TRUE,
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX gallery_album_shares_album_idx
    ON /* TEMPLATE: schema */gallery_album_shares (album_id, created_at DESC)
    WHERE revoked_at IS NULL;

CREATE INDEX gallery_album_shares_token_idx
    ON /* TEMPLATE: schema */gallery_album_shares (token)
    WHERE revoked_at IS NULL;

-- +goose Down

DROP TABLE IF EXISTS /* TEMPLATE: schema */gallery_album_shares;
