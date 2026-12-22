-- +goose Up
-- The listings the last complete full scan saw, in the feed's order: how far
-- down the feed a scan that broke off got is told by it.
CREATE TABLE gem_feed_order (
    source   TEXT   NOT NULL,
    category TEXT   NOT NULL,
    ids      TEXT[] NOT NULL,
    PRIMARY KEY (source, category)
);

-- +goose Down
DROP TABLE gem_feed_order;
