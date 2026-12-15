-- Revierte 000005_saved_places.

SET search_path TO accesspath, public;

DROP INDEX IF EXISTS idx_saved_place_user_created_at;
DROP INDEX IF EXISTS idx_saved_place_place_id;

DROP TABLE IF EXISTS saved_place;
