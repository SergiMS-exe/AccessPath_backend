package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RefreshClaim es el resultado de reclamar (rotar) un refresh token.
type RefreshClaim struct {
	SessionID string
	UserID    int64
}

// Resultados posibles de ClaimRefresh cuando no hay claim directo.
var (
	ErrRefreshUnknown = errors.New("refresh token unknown")
	ErrRefreshExpired = errors.New("refresh token expired")
	ErrRefreshRevoked = errors.New("refresh token revoked")
	// ErrRefreshReused: el token ya se roto y fuera del margen de gracia.
	ErrRefreshReused = errors.New("refresh token reused")
)

// SessionRepository gestiona sesiones y refresh tokens hasheados.
type SessionRepository interface {
	// CreateSession crea la sesion y su primer refresh token.
	CreateSession(ctx context.Context, userID int64, tokenHash string, refreshTTL, sessionMaxAge time.Duration) (sessionID string, err error)
	// Rotate canjea tokenHash por newHash. Si el token ya fue rotado dentro de
	// grace, se acepta (refresco simultaneo legitimo) y se emite otro token
	// hermano; fuera de grace se revoca toda la sesion (reutilizacion).
	Rotate(ctx context.Context, tokenHash, newHash string, refreshTTL, grace time.Duration) (*RefreshClaim, error)
	// AdoptLegacy registra un refresh token antiguo (ya canjeado) y crea una
	// sesion nueva con newHash. Devuelve ErrRefreshReused si ya se canjeo.
	AdoptLegacy(ctx context.Context, userID int64, legacyHash, newHash string, refreshTTL, sessionMaxAge, legacyExp time.Duration) (sessionID string, err error)
	// RevokeByToken revoca la sesion del token. Idempotente; devuelve el user.
	RevokeByToken(ctx context.Context, tokenHash string) error
	RevokeAllForUser(ctx context.Context, userID int64, reason string) error
	// IsActive indica si la sesion existe, no esta revocada ni caducada.
	IsActive(ctx context.Context, sessionID string) (bool, error)
	// PurgeExpired borra sesiones caducadas/revocadas antiguas y tokens vencidos.
	PurgeExpired(ctx context.Context, olderThan time.Duration) (int64, error)
}

type pgSessionRepository struct{ db *pgxpool.Pool }

func NewSessionRepository(db *pgxpool.Pool) SessionRepository { return &pgSessionRepository{db: db} }

var _ SessionRepository = (*pgSessionRepository)(nil)

func secs(d time.Duration) float64 { return d.Seconds() }

func (r *pgSessionRepository) CreateSession(ctx context.Context, userID int64, tokenHash string, refreshTTL, sessionMaxAge time.Duration) (string, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	id, err := createSessionTx(ctx, tx, userID, tokenHash, refreshTTL, sessionMaxAge)
	if err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

func createSessionTx(ctx context.Context, tx pgx.Tx, userID int64, tokenHash string, refreshTTL, sessionMaxAge time.Duration) (string, error) {
	var id string
	err := tx.QueryRow(ctx,
		`INSERT INTO auth_session (user_id, expires_at)
		 VALUES ($1, NOW() + make_interval(secs => $2))
		 RETURNING id::text`, userID, secs(sessionMaxAge)).Scan(&id)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO refresh_token (session_id, token_hash, expires_at)
		 VALUES ($1::uuid, $2, NOW() + make_interval(secs => $3))`, id, tokenHash, secs(refreshTTL))
	return id, err
}

func (r *pgSessionRepository) Rotate(ctx context.Context, tokenHash, newHash string, refreshTTL, grace time.Duration) (*RefreshClaim, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// Camino normal: reclamar atomicamente un token vivo y sin rotar.
	var claim RefreshClaim
	err = tx.QueryRow(ctx,
		`UPDATE refresh_token rt SET rotated_at = NOW()
		 FROM auth_session s
		 WHERE rt.token_hash = $1 AND rt.rotated_at IS NULL AND rt.expires_at > NOW()
		   AND s.id = rt.session_id AND s.revoked_at IS NULL AND s.expires_at > NOW()
		 RETURNING rt.session_id::text, s.user_id`, tokenHash).Scan(&claim.SessionID, &claim.UserID)
	if err == nil {
		if err := touchAndInsert(ctx, tx, claim.SessionID, newHash, refreshTTL); err != nil {
			return nil, err
		}
		return &claim, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// Diagnostico del fallo.
	var (
		sessionID  string
		userID     int64
		expired    bool
		rotatedAgo *float64
		revoked    bool
		sessExpire bool
	)
	err = tx.QueryRow(ctx,
		`SELECT rt.session_id::text, s.user_id, rt.expires_at <= NOW(),
		        EXTRACT(EPOCH FROM (NOW() - rt.rotated_at))::float8,
		        s.revoked_at IS NOT NULL, s.expires_at <= NOW()
		 FROM refresh_token rt JOIN auth_session s ON s.id = rt.session_id
		 WHERE rt.token_hash = $1`, tokenHash).
		Scan(&sessionID, &userID, &expired, &rotatedAgo, &revoked, &sessExpire)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRefreshUnknown
	}
	if err != nil {
		return nil, err
	}
	if revoked {
		return nil, ErrRefreshRevoked
	}
	if sessExpire || (expired && rotatedAgo == nil) {
		return nil, ErrRefreshExpired
	}
	if rotatedAgo != nil {
		if *rotatedAgo <= grace.Seconds() {
			// Refresco simultaneo legitimo: otro token hermano.
			if err := touchAndInsert(ctx, tx, sessionID, newHash, refreshTTL); err != nil {
				return nil, err
			}
			return &RefreshClaim{SessionID: sessionID, UserID: userID}, tx.Commit(ctx)
		}
		// Reutilizacion: se revoca la sesion entera y se persiste la revocacion.
		if _, err := tx.Exec(ctx,
			`UPDATE auth_session SET revoked_at = NOW(), revoked_reason = 'reuse_detected'
			 WHERE id = $1::uuid AND revoked_at IS NULL`, sessionID); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return nil, ErrRefreshReused
	}
	return nil, ErrRefreshUnknown
}

func touchAndInsert(ctx context.Context, tx pgx.Tx, sessionID, newHash string, refreshTTL time.Duration) error {
	if _, err := tx.Exec(ctx, `UPDATE auth_session SET last_used_at = NOW() WHERE id = $1::uuid`, sessionID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO refresh_token (session_id, token_hash, expires_at)
		 VALUES ($1::uuid, $2, NOW() + make_interval(secs => $3))`, sessionID, newHash, secs(refreshTTL))
	return err
}

func (r *pgSessionRepository) AdoptLegacy(ctx context.Context, userID int64, legacyHash, newHash string, refreshTTL, sessionMaxAge, legacyExp time.Duration) (string, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// La sesion "legacy" guarda el hash del token antiguo ya rotado: un segundo
	// canje del mismo token cae en Rotate -> reutilizacion.
	var legacySession string
	err = tx.QueryRow(ctx,
		`INSERT INTO auth_session (user_id, expires_at) VALUES ($1, NOW() + make_interval(secs => $2))
		 RETURNING id::text`, userID, secs(sessionMaxAge)).Scan(&legacySession)
	if err != nil {
		return "", err
	}
	tag, err := tx.Exec(ctx,
		`INSERT INTO refresh_token (session_id, token_hash, expires_at, rotated_at)
		 VALUES ($1::uuid, $2, NOW() + make_interval(secs => $3), NOW())
		 ON CONFLICT (token_hash) DO NOTHING`, legacySession, legacyHash, secs(legacyExp))
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrRefreshReused
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO refresh_token (session_id, token_hash, expires_at)
		 VALUES ($1::uuid, $2, NOW() + make_interval(secs => $3))`, legacySession, newHash, secs(refreshTTL)); err != nil {
		return "", err
	}
	return legacySession, tx.Commit(ctx)
}

func (r *pgSessionRepository) RevokeByToken(ctx context.Context, tokenHash string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE auth_session SET revoked_at = NOW(), revoked_reason = 'logout'
		 WHERE revoked_at IS NULL AND id = (SELECT session_id FROM refresh_token WHERE token_hash = $1)`, tokenHash)
	return err
}

func (r *pgSessionRepository) RevokeAllForUser(ctx context.Context, userID int64, reason string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE auth_session SET revoked_at = NOW(), revoked_reason = $2
		 WHERE user_id = $1 AND revoked_at IS NULL`, userID, reason)
	return err
}

func (r *pgSessionRepository) IsActive(ctx context.Context, sessionID string) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM auth_session
		   WHERE id = $1::uuid AND revoked_at IS NULL AND expires_at > NOW())`, sessionID).Scan(&ok)
	return ok, err
}

func (r *pgSessionRepository) PurgeExpired(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := r.db.Exec(ctx,
		`DELETE FROM auth_session
		 WHERE (expires_at < NOW() - make_interval(secs => $1))
		    OR (revoked_at IS NOT NULL AND revoked_at < NOW() - make_interval(secs => $1))`, secs(olderThan))
	return tag.RowsAffected(), err
}

// --- Tokens de un solo uso -------------------------------------------------

// Propositos de user_token.
const (
	PurposeEmailVerify   = "email_verify"
	PurposePasswordReset = "password_reset"
)

var ErrUserTokenInvalid = errors.New("user token invalid")

// UserTokenRepository gestiona tokens de un solo uso hasheados.
type UserTokenRepository interface {
	// Create invalida los tokens pendientes del mismo proposito y crea uno.
	Create(ctx context.Context, userID int64, purpose, tokenHash string, ttl time.Duration) error
	// Consume marca el token como usado (atomico) y devuelve el usuario.
	Consume(ctx context.Context, purpose, tokenHash string) (userID int64, err error)
}

type pgUserTokenRepository struct{ db *pgxpool.Pool }

func NewUserTokenRepository(db *pgxpool.Pool) UserTokenRepository {
	return &pgUserTokenRepository{db: db}
}

var _ UserTokenRepository = (*pgUserTokenRepository)(nil)

func (r *pgUserTokenRepository) Create(ctx context.Context, userID int64, purpose, tokenHash string, ttl time.Duration) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx,
		`UPDATE user_token SET used_at = NOW() WHERE user_id = $1 AND purpose = $2 AND used_at IS NULL`,
		userID, purpose); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO user_token (user_id, purpose, token_hash, expires_at)
		 VALUES ($1, $2, $3, NOW() + make_interval(secs => $4))`,
		userID, purpose, tokenHash, secs(ttl)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *pgUserTokenRepository) Consume(ctx context.Context, purpose, tokenHash string) (int64, error) {
	var uid int64
	err := r.db.QueryRow(ctx,
		`UPDATE user_token SET used_at = NOW()
		 WHERE purpose = $1 AND token_hash = $2 AND used_at IS NULL AND expires_at > NOW()
		 RETURNING user_id`, purpose, tokenHash).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrUserTokenInvalid
	}
	return uid, err
}
