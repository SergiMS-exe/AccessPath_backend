-- Datos sinteticos para la prueba de carga. SOLO en una base desechable cuyo
-- nombre contenga "load": 5.000 usuarios, 50.000 lugares, 500.000 fichas de
-- catalogo y 150.000 valoraciones.
DO $$ BEGIN
    IF current_database() NOT LIKE '%load%' THEN
        RAISE EXCEPTION 'la base "%" no parece de pruebas: su nombre debe contener "load"', current_database();
    END IF;
END $$;

SET search_path = accesspath, geo, public;
SET synchronous_commit = off;
SET maintenance_work_mem = '512MB';

INSERT INTO "user" (username, email, password_hash)
SELECT 'load_' || g, 'load' || g || '@example.com', 'x' FROM generate_series(1, 5000) g;
CREATE TEMP TABLE u AS SELECT id, row_number() OVER (ORDER BY id) n FROM "user" WHERE email LIKE 'load%';

CREATE TEMP TABLE w AS SELECT
    array['Cafetería','Restaurante','Museo','Hotel','Farmacia','Biblioteca','Teatro','Parque','Tienda','Bar','Panadería','Clínica','Librería','Mercado','Peluquería','Zapatería','Gimnasio','Óptica','Supermercado','Ferretería','Taller','Academia','Floristería','Heladería','Pizzería','Sidrería','Hostal','Colegio','Estanco','Joyería'] t,
    array['Central','San Juan','La Plaza','Rialto','El Fontán','Asturias','Los Ángeles','Santa Ana','Mar','Montaña','Norte','del Sol','La Estación','Mayor','Oriental','Reina','Lucía','Peñalba','Güelu','Covadonga'] n,
    array['Oviedo','Gijón','Madrid','Barcelona','Sevilla','Valencia','Bilbao','Zaragoza'] c,
    array[43.36,43.54,40.42,41.39,37.39,39.47,43.26,41.65]::float[] la,
    array[-5.85,-5.66,-3.70,2.17,-5.99,-0.38,-2.93,-0.89]::float[] lo,
    array['cafe','restaurant','museum','hotel','pharmacy','library','theater','park','shop','other'] k;

CREATE FUNCTION pg_temp.pick(i bigint, s bigint, m int) RETURNS int LANGUAGE sql IMMUTABLE AS
    $$ SELECT 1 + ((hashint8extended(i, s) & 9007199254740991) % m)::int $$;
CREATE FUNCTION pg_temp.word(i bigint) RETURNS text LANGUAGE sql IMMUTABLE AS
    $$ SELECT initcap(translate(left(md5(i::text), 7), '0123456789', 'aeioulnrst')) $$;

INSERT INTO place (name, address, latitude, longitude, created_by, category, published, moderation_status, created_at)
SELECT t[pg_temp.pick(g,1,30)] || ' ' || n[pg_temp.pick(g,2,20)] || ' ' || pg_temp.word(g),
       'Calle ' || n[pg_temp.pick(g,3,20)] || ' ' || g % 200 || ', ' || c[1 + g % 8],
       la[1 + g % 8] + (random() - .5) * .12, lo[1 + g % 8] + (random() - .5) * .16,
       (SELECT min(id) FROM u), k[pg_temp.pick(g,4,10)], true, 'verified', now() - random() * interval '700 days'
FROM w, generate_series(1, 50000) g;

INSERT INTO geo.place_catalog (id, source, name, address, city, country, latitude, longitude, category, operating_status, confidence)
SELECT 'load' || g, 'overture', t[pg_temp.pick(g,1,30)] || ' ' || n[pg_temp.pick(g,2,20)] || ' ' || pg_temp.word(g),
       'Calle ' || n[pg_temp.pick(g,3,20)] || ' ' || g % 300 || ', ' || c[1 + g % 8], c[1 + g % 8], 'ES',
       la[1 + g % 8] + (random() - .5) * .2, lo[1 + g % 8] + (random() - .5) * .2, 'restaurant', 'open', .8
FROM w, generate_series(1, 500000) g;

CREATE TEMP TABLE p AS SELECT id, row_number() OVER (ORDER BY id) n FROM place;
INSERT INTO submission (user_id, place_id, comment, created_at)
SELECT u.id, p.id, 'La entrada es accesible y el personal ayuda, aunque el pasillo se queda justo en hora punta.',
       now() - random() * interval '600 days'
FROM generate_series(0, 149999) g JOIN u ON u.n = 1 + g % 5000 JOIN p ON p.n = 2 + (g * 7) % 49999;
-- Un sitio muy popular: el primero.
INSERT INTO submission (user_id, place_id, comment)
SELECT u.id, (SELECT min(id) FROM p), 'Sitio muy visitado, con buena rampa.' FROM u WHERE u.n <= 2000;

INSERT INTO place_criterion_cache (place_id, criterion_id, n_yes, n_no, n_favorable, n_desfavorable, last_contribution_at)
SELECT p.id, c.id, 3, 1, 3, 1, now() - random() * interval '300 days'
FROM p JOIN criterion c ON (c.id + p.id) % 3 = 0;

VACUUM ANALYZE;
