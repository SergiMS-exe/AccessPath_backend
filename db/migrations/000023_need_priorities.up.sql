-- "Apto para mi": prioridades personales por criterio.
--
-- Son datos derivados del perfil de necesidades (posible dato de salud, art. 9
-- RGPD): solo existen mientras haya consentimiento vigente y se borran al
-- retirarlo (DELETE /me/profile) y con la cuenta (ON DELETE CASCADE).
-- level: imprescindible | preferible | no_afecta.

SET search_path TO accesspath, public;

CREATE TABLE user_need_priority (
    user_id      BIGINT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    criterion_id BIGINT NOT NULL REFERENCES criterion(id) ON DELETE CASCADE,
    level        TEXT   NOT NULL CHECK (level IN ('imprescindible', 'preferible', 'no_afecta')),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, criterion_id)
);
