SET search_path TO accesspath, public;

ALTER TABLE "user" DROP COLUMN IF EXISTS accessibility_profile_consent_version;
ALTER TABLE "user" DROP COLUMN IF EXISTS age_confirmed_at;
ALTER TABLE "user" DROP COLUMN IF EXISTS terms_version;
ALTER TABLE "user" DROP COLUMN IF EXISTS terms_accepted_at;
