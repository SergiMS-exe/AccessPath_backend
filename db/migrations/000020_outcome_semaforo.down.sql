SET search_path TO accesspath, public;

ALTER TABLE place_criterion_cache
    DROP COLUMN IF EXISTS n_desfavorable,
    DROP COLUMN IF EXISTS n_parcial,
    DROP COLUMN IF EXISTS n_favorable;
ALTER TABLE contribution DROP COLUMN IF EXISTS outcome;
ALTER TABLE answer_option DROP COLUMN IF EXISTS outcome;
DROP FUNCTION IF EXISTS accesspath.option_outcome(TEXT, BOOLEAN, SMALLINT, BOOLEAN);
