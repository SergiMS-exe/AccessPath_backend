-- Sesiones de servidor, refresh tokens hasheados con rotacion y tokens de un
-- solo uso (verificacion de email y recuperacion de contrasena).
-- Los tokens nunca se guardan en claro: solo su SHA-256 en hexadecimal.

SET search_path TO accesspath, public;

ALTER TABLE "user" ADD COLUMN email_verified_at   TIMESTAMPTZ;
ALTER TABLE "user" ADD COLUMN password_changed_at TIMESTAMPTZ;

CREATE TABLE auth_session (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        BIGINT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at     TIMESTAMPTZ NOT NULL,
    revoked_at     TIMESTAMPTZ,
    revoked_reason TEXT
);
CREATE INDEX idx_auth_session_user ON auth_session(user_id) WHERE revoked_at IS NULL;

CREATE TABLE refresh_token (
    id         BIGSERIAL PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES auth_session(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL,
    rotated_at TIMESTAMPTZ
);
CREATE INDEX idx_refresh_token_session ON refresh_token(session_id);
CREATE INDEX idx_refresh_token_expires ON refresh_token(expires_at);

CREATE TABLE user_token (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    purpose    TEXT NOT NULL CHECK (purpose IN ('email_verify', 'password_reset')),
    token_hash TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ
);
CREATE INDEX idx_user_token_user ON user_token(user_id, purpose);
