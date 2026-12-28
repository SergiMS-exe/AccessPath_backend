-- Categoria de los lugares + indices para filtrar por criterio.
--
-- place.category usa la misma lista que PlaceCategory del movil: restaurant,
-- cafe, hotel, museum, theater, library, shop, mall, hospital, pharmacy, park,
-- transport, other. Lo desconocido queda en 'other'. Se rellena desde
-- geo.place_catalog (source + external_id) para los lugares existentes y se
-- calcula con la misma funcion al crear/importar.

SET search_path TO accesspath, public;

CREATE OR REPLACE FUNCTION accesspath.place_category(raw TEXT)
RETURNS TEXT
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN raw IS NULL OR btrim(raw) = '' THEN 'other'
        WHEN lower(raw) ~ '(^|[._ -])(cafe|cafeteria|coffee|coffee_shop|coffeehouse|tea_room)([._ -]|$)' THEN 'cafe'
        WHEN lower(raw) ~ '(restaurant|restaurante|food|fast_food|pizza|tapas|(^|[._ -])bar([._ -]|$)|(^|[._ -])pub([._ -]|$))' THEN 'restaurant'
        WHEN lower(raw) ~ '(hotel|hostel|lodging|motel|bed_and_breakfast|guest_house)' THEN 'hotel'
        WHEN lower(raw) ~ '(museum|museo)' THEN 'museum'
        WHEN lower(raw) ~ '(theater|theatre|teatro|cinema|performing_arts)' THEN 'theater'
        WHEN lower(raw) ~ '(library|biblioteca)' THEN 'library'
        WHEN lower(raw) ~ '(^|[._ -])(mall|shopping_center|shopping_centre)([._ -]|$)' THEN 'mall'
        WHEN lower(raw) ~ '(pharmacy|farmacia|drugstore)' THEN 'pharmacy'
        WHEN lower(raw) ~ '(hospital|clinic|medical_center|medical_clinic|medical_office|medical_group|medical_practice|^medical$|(^|[._ -])(doctor|dentist)([._ -]|$))' THEN 'hospital'
        WHEN lower(raw) ~ '(transport|transit|station|airport|(^|[._ -])(bus|train|metro|taxi|parking|ferry)([._ -]|$))' THEN 'transport'
        WHEN lower(raw) ~ '((^|[._ -])park([._ -]|$)|parque|garden|playground)' THEN 'park'
        WHEN lower(raw) ~ '(shop|store|tienda|supermarket|market|bakery|clothing)' THEN 'shop'
        ELSE 'other'
    END
$$;

ALTER TABLE place ADD COLUMN category TEXT NOT NULL DEFAULT 'other'
    CHECK (category IN ('restaurant','cafe','hotel','museum','theater','library','shop','mall',
                        'hospital','pharmacy','park','transport','other'));

UPDATE place p
   SET category = accesspath.place_category(c.category)
  FROM geo.place_catalog c
 WHERE p.external_id IS NOT NULL AND c.id = p.external_id AND c.source = p.source;

CREATE INDEX idx_place_category ON place (category) WHERE deleted_at IS NULL AND moderation_status = 'verified';

-- Filtrar por criterio: el acceso es por (criterion_id) -> lugares, ademas de la PK (place_id, criterion_id).
CREATE INDEX idx_pcc_criterion_state ON place_criterion_cache (criterion_id, place_id)
    INCLUDE (n_favorable, n_parcial, n_desfavorable, last_contribution_at);
CREATE INDEX idx_criterion_key ON criterion (key) WHERE active = TRUE;
