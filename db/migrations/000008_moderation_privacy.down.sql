SET search_path TO accesspath, public;

DROP TABLE IF EXISTS moderation_action;
DROP TABLE IF EXISTS user_block;
DROP TABLE IF EXISTS report;
ALTER TABLE photo DROP COLUMN IF EXISTS hidden_at;
ALTER TABLE submission DROP COLUMN IF EXISTS hidden_at;
ALTER TABLE "user" DROP COLUMN IF EXISTS username_derived;
ALTER TABLE "user" DROP COLUMN IF EXISTS anonymized_at;
ALTER TABLE "user" DROP COLUMN IF EXISTS role;
