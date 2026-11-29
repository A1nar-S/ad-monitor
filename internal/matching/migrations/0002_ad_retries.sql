-- +goose Up
-- Ads some search needs the page of, whose page could not be read: tried
-- again at next_at, attempts times so far.
CREATE TABLE ad_retries (
    source      TEXT        NOT NULL,
    external_id TEXT        NOT NULL,
    listing     JSONB       NOT NULL, -- the events.ListingDiscovered to match
    attempts    INTEGER     NOT NULL DEFAULT 0,
    next_at     TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (source, external_id)
);
CREATE INDEX idx_ad_retries_next ON ad_retries (next_at);

-- +goose Down
DROP TABLE ad_retries;
