SET search_path TO accesspath, public;

DROP TABLE IF EXISTS user_token;
DROP TABLE IF EXISTS refresh_token;
DROP TABLE IF EXISTS auth_session;
ALTER TABLE "user" DROP COLUMN IF EXISTS password_changed_at;
ALTER TABLE "user" DROP COLUMN IF EXISTS email_verified_at;
