-- Indices de busqueda del catalogo y de los lugares propios.
--
-- Objetivo: que el buscador use indices en lugar de hacer un Seq Scan sobre
-- todo el catalogo. El predicado anterior era:
--
--   strpos(lower(name), lower($1)) > 0
--   OR strpos(lower(COALESCE(address, '')), lower($1)) > 0
--   OR similarity(name, $1) > 0.2
--
-- Ninguna de esas tres ramas es indexable: `similarity() > const` solo se
-- indexa a traves del operador `%` (que usa pg_trgm.similarity_threshold) y
-- la rama envuelta en COALESCE() tampoco. Por eso PostgreSQL caia en un
-- Seq Scan, cuyo coste crecia linealmente con el tamano del catalogo
-- (72 ms con 14.552 filas -> ~10 s con las 2,2 M de Espana).
--
-- El predicado nuevo usa tres formas indexables:
--
--   name ILIKE '%q%'      -> indice GIN/GiST de trigramas (subcadena)
--   address ILIKE '%q%'   -> indice GIN de trigramas (subcadena)
--   name %> q             -> indice GiST de trigramas (similitud por palabra)
--
-- Sobre `%>`: el operador de word_similarity solo lo soporta el indice
-- GiST de pg_trgm (el GIN no lo cubre). Devuelve la similitud entre la
-- consulta y la mejor palabra del nombre, que es justo lo que espera un
-- buscador de sitios ("reactiva" -> "Reactiva Lugones"), y es mucho mas
-- selectivo que la similitud global: con 56.856 filas devuelve 1 resultado
-- en vez de 48, y el indice devuelve 53 candidatos en vez de 4.619.
--
-- Ver docs/TECNICO_CATALOGO_LUGARES.md (apartado 8).

SET search_path TO accesspath, public;

-- Umbrales con los que va a buscar la aplicacion (ver pkg/database/postgres.go).
-- Se fijan antes de crear los indices para que queden coherentes con las
-- consultas: el indice GiST de trigramas guarda penalizaciones calculadas con
-- estos umbrales, asi que si se cambian hay que reindexar.
LOAD 'pg_trgm';
SET pg_trgm.similarity_threshold = 0.2;
SET pg_trgm.word_similarity_threshold = 0.5;

-- Catalogo externo: GiST para similitud por palabra y subcadena en el nombre.
CREATE INDEX IF NOT EXISTS idx_catalog_name_gist
    ON geo.place_catalog USING gist (name gist_trgm_ops);

-- Lugares propios (los que tienen valoraciones): mismo esquema de indices.
CREATE INDEX IF NOT EXISTS idx_place_name_gist
    ON place USING gist (name gist_trgm_ops);

-- Las estadísticas del planner son decisivas: con stats obsoletas puede
-- elegir un Seq Scan aunque el indice sea mucho mas rapido.
ANALYZE geo.place_catalog;
ANALYZE place;
