-- +goose Up
-- What the export gives beyond the cards: a listing's photos and full text
-- as its ad page had them, and when a source last listed it. Gems rated
-- before get them when they are rated again.
ALTER TABLE gems
    ADD COLUMN photos      JSONB       NOT NULL DEFAULT '[]',
    ADD COLUMN description TEXT        NOT NULL DEFAULT '',
    ADD COLUMN last_seen   TIMESTAMPTZ;

-- +goose Down
ALTER TABLE gems DROP COLUMN last_seen, DROP COLUMN description, DROP COLUMN photos;
