-- Sitios guardados (favoritos) del usuario.
--
-- Es un concepto PROPIO, distinto de `collection`:
--
--   - `collection` es una lista arbitraria que el usuario crea, nombra y
--     organiza (p.ej. "mis bares de copas", "volver a visitar").
--   - `saved_place` es el boton de "guardar" de la ficha de un sitio: una
--     unica lista por usuario, sin nombre, que la app movil muestra en
--     "Sitios guardados".
--
-- Por eso la clave primaria es compuesta (user_id, place_id): un usuario
-- guarda cada sitio como mucho una vez. Guardar dos veces el mismo sitio no
-- es un error (el INSERT es idempotente con ON CONFLICT DO NOTHING).
--
-- El borrado en cascada limpia los guardados cuando se borra el usuario o el
-- lugar (el lugar se borra en cascada fisica; el soft delete solo oculta el
-- lugar y la consulta de listado lo filtra con deleted_at IS NULL).
--
-- La lista se ordena por `created_at DESC`: los guardados mas recientes
-- primero, que es lo que espera el movil.

SET search_path TO accesspath, public;

CREATE TABLE IF NOT EXISTS saved_place (
    user_id    BIGINT      NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    place_id   BIGINT      NOT NULL REFERENCES place(id)      ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, place_id)
);

-- Listar por lugar: "quien ha guardado este sitio".
CREATE INDEX IF NOT EXISTS idx_saved_place_place_id
    ON saved_place (place_id);

-- Listar los guardados de un usuario en orden (el indice de la PK solo
-- cubre el orden por user_id, no por fecha).
CREATE INDEX IF NOT EXISTS idx_saved_place_user_created_at
    ON saved_place (user_id, created_at DESC);
