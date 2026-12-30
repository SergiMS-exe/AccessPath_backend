SET search_path TO accesspath, public;

CREATE INDEX IF NOT EXISTS idx_submission_place
    ON submission (place_id) WHERE deleted_at IS NULL;

DROP INDEX IF EXISTS idx_submission_place_recent;
DROP INDEX IF EXISTS idx_place_verified_recent;
DROP INDEX IF EXISTS idx_place_search_address_trgm;
