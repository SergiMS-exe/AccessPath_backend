-- "Cuenta tu experiencia": fotos con descripcion, identificador de cliente
-- (reintentos idempotentes) y miniatura.
--
-- La etiqueta de la foto sigue en photo.suggested_slot (entrada, aseo, rampa,
-- ascensor, interior, otra); se valida en el servicio, no con CHECK, para no
-- rechazar filas antiguas con valores libres.

SET search_path TO accesspath, public;

ALTER TABLE photo ADD COLUMN description      TEXT;
ALTER TABLE photo ADD COLUMN client_id        TEXT;
ALTER TABLE photo ADD COLUMN thumb_url        TEXT;
ALTER TABLE photo ADD COLUMN thumb_object_key TEXT;
ALTER TABLE photo ADD COLUMN updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW();

-- Un reintento con el mismo client_id no duplica la foto.
CREATE UNIQUE INDEX uq_photo_client_id
    ON photo (submission_id, client_id)
    WHERE client_id IS NOT NULL AND deleted_at IS NULL;

-- Vincula las fotos existentes con la respuesta propia del criterio que
-- ilustran (mismo mapeo que usa el servidor: entrada y rampa -> acceso.entrada,
-- aseo -> aseos.existe, ascensor -> movilidad_interior.ascensor, interior ->
-- movilidad_interior.circulacion). Despues se recalcula n_photos.
UPDATE photo p
   SET contribution_id = c.id
  FROM contribution c
  JOIN criterion cr ON cr.id = c.criterion_id
  JOIN (VALUES ('entrada', 'acceso.entrada'), ('rampa', 'acceso.entrada'),
               ('aseo', 'aseos.existe'), ('ascensor', 'movilidad_interior.ascensor'),
               ('interior', 'movilidad_interior.circulacion')) AS m(slot, key) ON m.key = cr.key
 WHERE p.submission_id = c.submission_id
   AND p.deleted_at IS NULL AND p.contribution_id IS NULL
   AND c.deleted_at IS NULL AND p.suggested_slot = m.slot;

UPDATE place_criterion_cache pcc
   SET n_photos = s.n
  FROM (SELECT c.place_id, c.criterion_id,
               COUNT(*) FILTER (WHERE EXISTS (SELECT 1 FROM photo p
                                               WHERE p.contribution_id = c.id AND p.deleted_at IS NULL)) AS n
          FROM contribution c WHERE c.deleted_at IS NULL
         GROUP BY c.place_id, c.criterion_id) s
 WHERE pcc.place_id = s.place_id AND pcc.criterion_id = s.criterion_id;
