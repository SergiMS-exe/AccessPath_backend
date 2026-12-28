SET search_path TO accesspath, public;

DROP INDEX IF EXISTS uq_photo_client_id;
ALTER TABLE photo DROP COLUMN IF EXISTS updated_at;
ALTER TABLE photo DROP COLUMN IF EXISTS thumb_object_key;
ALTER TABLE photo DROP COLUMN IF EXISTS thumb_url;
ALTER TABLE photo DROP COLUMN IF EXISTS client_id;
ALTER TABLE photo DROP COLUMN IF EXISTS description;
