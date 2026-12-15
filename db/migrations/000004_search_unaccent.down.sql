-- Revierte 000004_search_unaccent.

SET search_path TO accesspath, public;

DROP INDEX IF EXISTS accesspath.idx_place_search_name_trgm;
DROP INDEX IF EXISTS accesspath.idx_place_search_name_gist;
DROP INDEX IF EXISTS geo.idx_catalog_search_name_trgm;
DROP INDEX IF EXISTS geo.idx_catalog_search_name_gist;
DROP INDEX IF EXISTS geo.idx_catalog_search_address_trgm;

-- Los indices sobre el texto sin normalizar vuelven a su sitio.
CREATE INDEX IF NOT EXISTS idx_catalog_name_trgm
    ON geo.place_catalog USING gin (name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_catalog_name_gist
    ON geo.place_catalog USING gist (name gist_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_catalog_address_trgm
    ON geo.place_catalog USING gin (address gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_place_name_trgm
    ON accesspath.place USING gin (name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_place_name_gist
    ON accesspath.place USING gist (name gist_trgm_ops);

ALTER TABLE accesspath.place DROP COLUMN IF EXISTS search_address;
ALTER TABLE accesspath.place DROP COLUMN IF EXISTS search_name;
ALTER TABLE geo.place_catalog DROP COLUMN IF EXISTS search_address;
ALTER TABLE geo.place_catalog DROP COLUMN IF EXISTS search_name;

DROP FUNCTION IF EXISTS accesspath.like_escape(text);
DROP FUNCTION IF EXISTS accesspath.normalize_text(text);
DROP FUNCTION IF EXISTS accesspath.immutable_unaccent(text);
