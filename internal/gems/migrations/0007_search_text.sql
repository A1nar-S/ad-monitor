-- +goose Up
-- What a gem's words are searched in: heading, title and, once its ad page
-- was read, the full text, normalized (textutil.Normalize). Gems rated
-- before get the first two, as they are, until they are rated again.
ALTER TABLE gems ADD COLUMN search_text TEXT NOT NULL DEFAULT '';
UPDATE gems SET search_text = lower(heading || ' ' || title);

-- +goose Down
ALTER TABLE gems DROP COLUMN search_text;
