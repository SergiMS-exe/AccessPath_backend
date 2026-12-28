-- Consentimientos y edad minima.
--
-- terms_*          : version y fecha de los terminos/politica aceptados al registrarse.
-- age_confirmed_at : declaracion de edad minima (14 anos) hecha en el registro.
-- accessibility_profile_consent_version: version del texto informativo que el
--   usuario vio al dar su consentimiento explicito para el perfil de
--   necesidades (dato posiblemente de salud, art. 9 RGPD). La fecha ya existe
--   en accessibility_profile_consent_at.

SET search_path TO accesspath, public;

ALTER TABLE "user" ADD COLUMN terms_accepted_at TIMESTAMPTZ;
ALTER TABLE "user" ADD COLUMN terms_version TEXT;
ALTER TABLE "user" ADD COLUMN age_confirmed_at TIMESTAMPTZ;
ALTER TABLE "user" ADD COLUMN accessibility_profile_consent_version TEXT;
