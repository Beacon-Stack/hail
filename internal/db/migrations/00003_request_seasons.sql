-- +goose Up

-- Which seasons of a show were asked for: every one (and ones announced
-- later), or the numbers listed, comma separated. Unused for movies.
ALTER TABLE requests ADD COLUMN all_seasons INTEGER NOT NULL DEFAULT 0 CHECK (all_seasons IN (0, 1));
ALTER TABLE requests ADD COLUMN seasons TEXT NOT NULL DEFAULT '';

-- +goose Down

ALTER TABLE requests DROP COLUMN seasons;
ALTER TABLE requests DROP COLUMN all_seasons;
