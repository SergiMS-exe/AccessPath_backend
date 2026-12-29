-- Textos cortos para mostrar la accesibilidad en una linea por criterio.
-- Solo anade columnas: los clientes antiguos siguen funcionando igual.
-- Los valores los pone db/dml.sql (idempotente) al arrancar.
SET search_path TO accesspath, public;

ALTER TABLE criterion     ADD COLUMN short_label TEXT NOT NULL DEFAULT '';
ALTER TABLE answer_option ADD COLUMN short_label TEXT NOT NULL DEFAULT '';
