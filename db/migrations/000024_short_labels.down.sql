SET search_path TO accesspath, public;

ALTER TABLE answer_option DROP COLUMN short_label;
ALTER TABLE criterion     DROP COLUMN short_label;
