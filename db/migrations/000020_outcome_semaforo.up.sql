-- Resultado explicito por respuesta (favorable | parcial | desfavorable |
-- sin_dato) y recuentos por resultado en la cache.
--
-- Problema que corrige: el semaforo suponia que exists=true es siempre bueno
-- (movilidad_interior.desnivel es al reves) y que una respuesta positiva sin
-- calidad nunca podia ser verde.
--
-- Regla de asignacion (misma que usa db/dml.sql al sembrar el catalogo):
--   "No lo se" / sin exists                         -> sin_dato
--   movilidad_interior.desnivel:
--       exists=false (todo a un nivel)              -> favorable
--       exists=true y calidad >= 2 (salvable)       -> parcial
--       exists=true y calidad 1 (insalvable)        -> desfavorable
--   resto de criterios:
--       exists=false                                -> desfavorable
--       exists=true y calidad NULL o >= 4           -> favorable
--       exists=true y calidad 2-3                   -> parcial
--       exists=true y calidad 1                     -> desfavorable
--
-- n_yes, n_no, n_unsure y quality_p50 conservan su significado para los
-- clientes antiguos.

SET search_path TO accesspath, public;

CREATE OR REPLACE FUNCTION accesspath.option_outcome(
    criterion_key TEXT, exists_value BOOLEAN, quality_value SMALLINT, is_unsure BOOLEAN)
RETURNS TEXT
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN is_unsure OR exists_value IS NULL THEN 'sin_dato'
        WHEN criterion_key = 'movilidad_interior.desnivel' THEN
            CASE WHEN exists_value = FALSE THEN 'favorable'
                 WHEN quality_value IS NOT NULL AND quality_value >= 2 THEN 'parcial'
                 ELSE 'desfavorable' END
        WHEN exists_value = FALSE THEN 'desfavorable'
        WHEN quality_value IS NULL OR quality_value >= 4 THEN 'favorable'
        WHEN quality_value >= 2 THEN 'parcial'
        ELSE 'desfavorable'
    END
$$;

ALTER TABLE answer_option
    ADD COLUMN outcome TEXT NOT NULL DEFAULT 'sin_dato'
    CHECK (outcome IN ('favorable', 'parcial', 'desfavorable', 'sin_dato'));

UPDATE answer_option o
   SET outcome = accesspath.option_outcome(c.key, o.exists_value, o.quality_value, o.is_unsure)
  FROM criterion c
 WHERE c.id = o.criterion_id;

ALTER TABLE contribution
    ADD COLUMN outcome TEXT NOT NULL DEFAULT 'sin_dato'
    CHECK (outcome IN ('favorable', 'parcial', 'desfavorable', 'sin_dato'));

-- Las contribuciones existentes copian el resultado de su opcion.
UPDATE contribution c
   SET outcome = o.outcome
  FROM answer_option o
 WHERE o.id = c.answer_option_id;

ALTER TABLE place_criterion_cache
    ADD COLUMN n_favorable    INT NOT NULL DEFAULT 0,
    ADD COLUMN n_parcial      INT NOT NULL DEFAULT 0,
    ADD COLUMN n_desfavorable INT NOT NULL DEFAULT 0;

-- Recalcula la cache existente.
UPDATE place_criterion_cache pcc
   SET n_favorable    = s.fav,
       n_parcial      = s.par,
       n_desfavorable = s.des
  FROM (
        SELECT place_id, criterion_id,
               COUNT(*) FILTER (WHERE outcome = 'favorable')    AS fav,
               COUNT(*) FILTER (WHERE outcome = 'parcial')      AS par,
               COUNT(*) FILTER (WHERE outcome = 'desfavorable') AS des
          FROM contribution
         WHERE deleted_at IS NULL
         GROUP BY place_id, criterion_id
       ) s
 WHERE pcc.place_id = s.place_id AND pcc.criterion_id = s.criterion_id;
