-- Revierte 000003_search_indexes.

SET search_path TO accesspath, public;

DROP INDEX IF EXISTS geo.idx_catalog_name_gist;
DROP INDEX IF EXISTS accesspath.idx_place_name_gist;
