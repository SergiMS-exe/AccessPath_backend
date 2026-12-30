-- Indices de rendimiento detectados con la prueba de carga (docs/RENDIMIENTO.md).
--
--  1. place.search_address no tenia indice de trigramas: el OR del buscador y
--     del listado con texto obligaba a recorrer la tabla entera aunque las
--     otras ramas si fueran indexables (155 ms -> 3 ms con 50.000 lugares).
--  2. El listado ordena por created_at DESC, id DESC sin indice que lo cubra.
--  3. "Que cuenta la gente" se pagina por created_at DESC, id DESC. Sustituye a
--     idx_submission_place, que es un prefijo del nuevo.
--
-- CREATE INDEX bloquea las escrituras de la tabla mientras se construye. Con
-- decenas de miles de filas son segundos; la API aplica las migraciones antes
-- de empezar a atender peticiones.

SET search_path TO accesspath, public;

CREATE INDEX IF NOT EXISTS idx_place_search_address_trgm
    ON place USING gin (search_address gin_trgm_ops);

CREATE INDEX IF NOT EXISTS idx_place_verified_recent
    ON place (created_at DESC, id DESC)
    WHERE deleted_at IS NULL AND moderation_status = 'verified';

CREATE INDEX IF NOT EXISTS idx_submission_place_recent
    ON submission (place_id, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

DROP INDEX IF EXISTS idx_submission_place;

ANALYZE place;
ANALYZE submission;
