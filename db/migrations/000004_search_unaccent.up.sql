-- Busqueda sin acentos, sin dieresis y sin caracteres especiales.
--
-- Objetivo: que el buscador encuentre los sitios aunque el usuario escriba
-- como le venga: sin tildes, sin la "dieresis" de la u, sin la enye y sin
-- puntuacion. Por ejemplo:
--
--   "guelu"    -> "Güelu Parga"        (dieresis)
--   "nuno"     -> "Joyería Nuño"       (enye)
--   "sideria"  -> "Sidería Seyma"       (tilde)
--   "cafe bar" -> "Café Baroja"         (tilde)
--   "penona jalon" -> "La Penona, Jalón" (coma)
--
-- Como funciona:
--
--   1. Se añade la extension `unaccent`, que traduce "Güelu" -> "Guelu",
--      "Sidrería" -> "Sidreria", "Ñuño" -> "Nuno".
--
--   2. `unaccent()` es STABLE (depende del diccionario y del search_path), asi
--      que no se puede usar ni en una columna generada ni en un indice. Se
--      envuelve en `immutable_unaccent()`, que fija el diccionario de la
--      extension y la marca IMMUTABLE.
--
--   3. `normalize_text()` va un paso más allá: quita los diacriticos, pasa a
--      minusculas y convierte cualquier racha de caracteres que no sean letra
--      ni digito (guiones, parentesis, barras, comas, puntos, apostrofes,
--      ampersands...) en un unico espacio. Se conservan los espacios porque
--      separan palabras: "sidreria de diego" tiene que seguir funcionando
--      contra "Sidreria De Diego".
--
--   4. Se añaden columnas generadas STORED `search_name` y `search_address`
--      con el texto ya normalizado. Al ser generadas, el ETL no cambia:
--      PostgreSQL las calcula al insertar.
--
--   5. Los indices de trigramas se crean sobre esas columnas, y las consultas
--      del buscador comparan contra el texto de busqueda normalizado con la
--      misma funcion. Asi los dos lados usan exactamente la misma regla y
--      nunca se desincronizan.
--
-- Ver docs/TECNICO_CATALOGO_LUGARES.md (apartado 8).

SET search_path TO accesspath, public;

CREATE EXTENSION IF NOT EXISTS unaccent;

-- Normaliza un texto: quita acentos y diacriticos (Güelu -> Guelu).
-- IMMUTABLE para poder usarse en columnas generadas e indices.
CREATE OR REPLACE FUNCTION accesspath.immutable_unaccent(text)
RETURNS text
LANGUAGE sql
IMMUTABLE
STRICT
PARALLEL SAFE
AS $$
    SELECT accesspath.unaccent('accesspath.unaccent'::regdictionary, $1);
$$;

-- Normalizacion completa para el buscador: sin diacriticos, en minusculas y
-- sin caracteres especiales (los grupos de puntuacion se convierten en un
-- unico espacio, y los espacios sobrantes se eliminan).
--
-- Se usa la clase POSIX [:punct:] (que con la collation UTF-8 de la base de
-- datos cubre tambien la puntuacion unicode) en lugar de una lista a mano.
-- Los simbolos que no son puntuacion (€, +, etc.) se dejan intactos: no
-- molestan para buscar y "10 euros" seguiría encontrando "10€".
CREATE OR REPLACE FUNCTION accesspath.normalize_text(text)
RETURNS text
LANGUAGE sql
IMMUTABLE
STRICT
PARALLEL SAFE
AS $$
    SELECT btrim(regexp_replace(
        accesspath.immutable_unaccent(lower($1)),
        '[[:punct:][:space:]]+', ' ', 'g'));
$$;

-- Escapa los comodines de LIKE para que se traten como texto literal
-- (buscar "100%" no debe devolver todo).
CREATE OR REPLACE FUNCTION accesspath.like_escape(text)
RETURNS text
LANGUAGE sql
IMMUTABLE
STRICT
PARALLEL SAFE
AS $$
    SELECT replace(replace(replace($1, '\', '\\'), '%', '\%'), '_', '\_');
$$;

-- =========================================================================
-- Columnas generadas
-- =========================================================================

ALTER TABLE geo.place_catalog
    ADD COLUMN IF NOT EXISTS search_name TEXT
        GENERATED ALWAYS AS (accesspath.normalize_text(name)) STORED;

ALTER TABLE geo.place_catalog
    ADD COLUMN IF NOT EXISTS search_address TEXT
        GENERATED ALWAYS AS (accesspath.normalize_text(COALESCE(address, ''))) STORED;

ALTER TABLE accesspath.place
    ADD COLUMN IF NOT EXISTS search_name TEXT
        GENERATED ALWAYS AS (accesspath.normalize_text(name)) STORED;

ALTER TABLE accesspath.place
    ADD COLUMN IF NOT EXISTS search_address TEXT
        GENERATED ALWAYS AS (accesspath.normalize_text(COALESCE(address, ''))) STORED;

-- =========================================================================
-- Indices: los de trigramas pasan a las columnas normalizadas
-- =========================================================================

CREATE INDEX IF NOT EXISTS idx_catalog_search_name_trgm
    ON geo.place_catalog USING gin (search_name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_catalog_search_name_gist
    ON geo.place_catalog USING gist (search_name gist_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_catalog_search_address_trgm
    ON geo.place_catalog USING gin (search_address gin_trgm_ops);

CREATE INDEX IF NOT EXISTS idx_place_search_name_trgm
    ON accesspath.place USING gin (search_name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_place_search_name_gist
    ON accesspath.place USING gist (search_name gist_trgm_ops);

-- Los indices sobre el texto sin normalizar dejan de usarse: el buscador
-- compara siempre contra las columnas `search_*`. Se quitan para no pagar
-- disco ni tiempo de escritura en cada importacion del catalogo.
DROP INDEX IF EXISTS geo.idx_catalog_name_trgm;
DROP INDEX IF EXISTS geo.idx_catalog_name_gist;
DROP INDEX IF EXISTS geo.idx_catalog_address_trgm;
DROP INDEX IF EXISTS accesspath.idx_place_name_trgm;
DROP INDEX IF EXISTS accesspath.idx_place_name_gist;

-- Las estadisticas del planner son decisivas: con stats obsoletas puede
-- elegir un Seq Scan aunque el indice sea mucho mas rapido.
ANALYZE geo.place_catalog;
ANALYZE accesspath.place;
