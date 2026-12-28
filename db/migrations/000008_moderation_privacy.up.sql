-- Moderacion, denuncias, bloqueos y soporte de borrado de cuenta.
--
-- role              : 'user' | 'moderator'. Se comprueba SIEMPRE en servidor.
-- anonymized_at     : fecha en que se anonimizo la cuenta (borrado).
-- username_derived  : cuentas antiguas cuyo alias se genero a partir del email
--                     (se propone cambiarlo; no se toca en silencio).
-- hidden_at         : contenido ocultado por moderacion (comentario / foto).
-- Las respuestas de accesibilidad (contribution) se conservan anonimizadas al
-- borrar la cuenta: son datos factuales agregados sobre lugares.

SET search_path TO accesspath, public;

ALTER TABLE "user" ADD COLUMN role TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'moderator'));
ALTER TABLE "user" ADD COLUMN anonymized_at TIMESTAMPTZ;
ALTER TABLE "user" ADD COLUMN username_derived BOOLEAN NOT NULL DEFAULT FALSE;

-- Alias antiguos: parte local del email saneada + sufijo hexadecimal de 4 (o
-- solo la parte local). Se marcan para ofrecer cambiarlos.
UPDATE "user" SET username_derived = TRUE
WHERE username = regexp_replace(lower(split_part(email, '@', 1)), '[^a-z0-9]+', '.', 'g')
   OR username ~ '^[a-z0-9.]+\.[0-9a-f]{4}$';

ALTER TABLE submission ADD COLUMN hidden_at TIMESTAMPTZ;
ALTER TABLE photo ADD COLUMN hidden_at TIMESTAMPTZ;

CREATE TABLE report (
    id            BIGSERIAL PRIMARY KEY,
    reporter_id   BIGINT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    target_type   TEXT NOT NULL CHECK (target_type IN ('comment', 'photo', 'place')),
    target_id     BIGINT NOT NULL,
    reason        TEXT NOT NULL CHECK (reason IN ('inapropiado', 'datos_personales', 'falso', 'spam', 'otro')),
    details       TEXT,
    status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'dismissed')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_by   BIGINT REFERENCES "user"(id) ON DELETE SET NULL,
    resolved_at   TIMESTAMPTZ
);
CREATE UNIQUE INDEX uq_report_open ON report (reporter_id, target_type, target_id) WHERE status = 'open';
CREATE INDEX idx_report_status ON report (status, created_at);

CREATE TABLE user_block (
    blocker_id BIGINT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    blocked_id BIGINT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (blocker_id, blocked_id),
    CHECK (blocker_id <> blocked_id)
);

-- Registro de decisiones de moderacion (no se borra con la cuenta del moderador).
CREATE TABLE moderation_action (
    id           BIGSERIAL PRIMARY KEY,
    moderator_id BIGINT REFERENCES "user"(id) ON DELETE SET NULL,
    action       TEXT NOT NULL CHECK (action IN ('hide', 'dismiss', 'verify_place', 'reject_place')),
    target_type  TEXT NOT NULL CHECK (target_type IN ('comment', 'photo', 'place')),
    target_id    BIGINT NOT NULL,
    report_id    BIGINT REFERENCES report(id) ON DELETE SET NULL,
    note         TEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_moderation_action_created ON moderation_action (created_at DESC);
