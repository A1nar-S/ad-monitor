-- +goose Up
-- What a foreign register said of a vehicle, for a while: the registers
-- count or charge for each question. vehicle is a hash of the VIN or plate,
-- so the table does not list whose cars were looked up.
CREATE TABLE history_reports (
    source   TEXT        NOT NULL,
    vehicle  BYTEA       NOT NULL,
    report   JSONB       NOT NULL,
    asked_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (source, vehicle)
);

-- The questions a user asked the registers in a day (UTC). user_id is the
-- subscriptions slice's.
CREATE TABLE history_use (
    user_id BIGINT NOT NULL,
    day     DATE   NOT NULL,
    lookups INT    NOT NULL,
    PRIMARY KEY (user_id, day)
);

-- +goose Down
DROP TABLE history_use;
DROP TABLE history_reports;
