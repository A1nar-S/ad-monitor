-- +goose Up
-- The ads stored at one address: ss.com reuses them, so a new ad can take
-- over another one's, and an ad is looked up by its link.
CREATE INDEX idx_listings_url ON listings (source, url);

-- Ad pages used to be read without checking which ad they show, so some ads
-- carry another one's facts. ss.com's list titles an ad with the start of
-- its text: where the text read does not start so, the page is read again.
UPDATE listings SET details = NULL, detailed_at = NULL
WHERE source = 'ss.com' AND details ? 'text'
  AND NOT starts_with(
      btrim(regexp_replace(details->>'text', '[\s\u00a0]+', ' ', 'g')),
      btrim(regexp_replace(title, '[\s\u00a0]+', ' ', 'g')));

-- +goose Down
DROP INDEX idx_listings_url;
