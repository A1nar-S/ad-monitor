-- +goose Up
-- past_prices: the prices an ad asked before, oldest first, as
-- [{"price": 8890, "seen": when it was last seen at it}]; [] = none known.
-- Changes are kept from this migration on.
-- on_sale_since: when an earlier ad of the same item, purged since, was first
-- seen; NULL = none, the ad's own first_seen_at counts.
ALTER TABLE listings
    ADD COLUMN past_prices   JSONB NOT NULL DEFAULT '[]',
    ADD COLUMN on_sale_since TIMESTAMPTZ;

-- +goose Down
ALTER TABLE listings DROP COLUMN on_sale_since, DROP COLUMN past_prices;
