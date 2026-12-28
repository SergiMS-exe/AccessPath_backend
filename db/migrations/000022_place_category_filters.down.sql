SET search_path TO accesspath, public;

DROP INDEX IF EXISTS idx_criterion_key;
DROP INDEX IF EXISTS idx_pcc_criterion_state;
DROP INDEX IF EXISTS idx_place_category;
ALTER TABLE place DROP COLUMN IF EXISTS category;
DROP FUNCTION IF EXISTS accesspath.place_category(TEXT);
