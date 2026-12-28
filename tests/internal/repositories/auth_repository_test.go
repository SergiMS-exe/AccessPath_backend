package repositories_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"accesspath/internal/repositories"
	"accesspath/pkg/token"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Estos tests necesitan una base PostgreSQL migrada y desechable:
//
//	TEST_DATABASE_URL=postgres://... go test ./tests/internal/repositories/
//
// Sin la variable se omiten.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL no definida")
	}
	pool, err := pgxpool.New(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func newUser(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	var id int64
	email := fmt.Sprintf("t%d@example.com", time.Now().UnixNano())
	require.NoError(t, pool.QueryRow(context.Background(),
		`INSERT INTO "user" (username, email, password_hash) VALUES ('t', $1, 'x') RETURNING id`, email).Scan(&id))
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM "user" WHERE id=$1`, id) })
	return id
}

func newToken(t *testing.T) (string, string) {
	t.Helper()
	raw, hash, err := token.NewOpaque()
	require.NoError(t, err)
	return raw, hash
}

const (
	ttl   = time.Hour
	maxAg = 24 * time.Hour
	grace = 2 * time.Second
)

func TestSession_RotateIssuesNewAndOldIsReusedAfterGrace(t *testing.T) {
	pool := testPool(t)
	repo := repositories.NewSessionRepository(pool)
	ctx := context.Background()
	uid := newUser(t, pool)

	_, h1 := newToken(t)
	sid, err := repo.CreateSession(ctx, uid, h1, ttl, maxAg)
	require.NoError(t, err)

	_, h2 := newToken(t)
	claim, err := repo.Rotate(ctx, h1, h2, ttl, grace)
	require.NoError(t, err)
	assert.Equal(t, sid, claim.SessionID)
	assert.Equal(t, uid, claim.UserID)

	// Dentro del margen: refresco simultaneo legitimo (se acepta).
	_, h3 := newToken(t)
	_, err = repo.Rotate(ctx, h1, h3, ttl, grace)
	require.NoError(t, err)

	// Fuera del margen: reutilizacion => se revoca toda la sesion.
	time.Sleep(grace + 500*time.Millisecond)
	_, h4 := newToken(t)
	_, err = repo.Rotate(ctx, h1, h4, ttl, grace)
	assert.ErrorIs(t, err, repositories.ErrRefreshReused)

	active, err := repo.IsActive(ctx, sid)
	require.NoError(t, err)
	assert.False(t, active, "la sesion queda revocada")

	// Los tokens hijos tambien dejan de valer.
	_, h5 := newToken(t)
	_, err = repo.Rotate(ctx, h2, h5, ttl, grace)
	assert.ErrorIs(t, err, repositories.ErrRefreshRevoked)
}

func TestSession_ConcurrentRefreshesAllSucceedWithinGrace(t *testing.T) {
	pool := testPool(t)
	repo := repositories.NewSessionRepository(pool)
	ctx := context.Background()
	uid := newUser(t, pool)
	_, h1 := newToken(t)
	sid, err := repo.CreateSession(ctx, uid, h1, ttl, maxAg)
	require.NoError(t, err)

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, h := newToken(t)
			_, errs[i] = repo.Rotate(ctx, h1, h, ttl, 10*time.Second)
		}(i)
	}
	wg.Wait()
	for _, e := range errs {
		assert.NoError(t, e)
	}
	active, _ := repo.IsActive(ctx, sid)
	assert.True(t, active, "refrescos simultaneos no revocan la sesion")
}

func TestSession_UnknownExpiredAndLogout(t *testing.T) {
	pool := testPool(t)
	repo := repositories.NewSessionRepository(pool)
	ctx := context.Background()
	uid := newUser(t, pool)

	_, hx := newToken(t)
	_, err := repo.Rotate(ctx, hx, "new", ttl, grace)
	assert.True(t, errors.Is(err, repositories.ErrRefreshUnknown))

	_, h1 := newToken(t)
	sid, err := repo.CreateSession(ctx, uid, h1, -time.Minute, maxAg) // ya caducado
	require.NoError(t, err)
	_, h2 := newToken(t)
	_, err = repo.Rotate(ctx, h1, h2, ttl, grace)
	assert.ErrorIs(t, err, repositories.ErrRefreshExpired)

	_, h3 := newToken(t)
	sid2, err := repo.CreateSession(ctx, uid, h3, ttl, maxAg)
	require.NoError(t, err)
	require.NoError(t, repo.RevokeByToken(ctx, h3))
	require.NoError(t, repo.RevokeByToken(ctx, h3), "idempotente")
	a, _ := repo.IsActive(ctx, sid2)
	assert.False(t, a)
	_ = sid
}

func TestSession_RevokeAllForUser(t *testing.T) {
	pool := testPool(t)
	repo := repositories.NewSessionRepository(pool)
	ctx := context.Background()
	uid := newUser(t, pool)
	var sids []string
	for i := 0; i < 3; i++ {
		_, h := newToken(t)
		sid, err := repo.CreateSession(ctx, uid, h, ttl, maxAg)
		require.NoError(t, err)
		sids = append(sids, sid)
	}
	require.NoError(t, repo.RevokeAllForUser(ctx, uid, "logout_all"))
	for _, s := range sids {
		a, _ := repo.IsActive(ctx, s)
		assert.False(t, a)
	}
}

func TestSession_AdoptLegacyOnlyOnce(t *testing.T) {
	pool := testPool(t)
	repo := repositories.NewSessionRepository(pool)
	ctx := context.Background()
	uid := newUser(t, pool)
	_, legacy := newToken(t)
	_, n1 := newToken(t)
	_, err := repo.AdoptLegacy(ctx, uid, legacy, n1, ttl, maxAg, ttl)
	require.NoError(t, err)
	_, n2 := newToken(t)
	_, err = repo.AdoptLegacy(ctx, uid, legacy, n2, ttl, maxAg, ttl)
	assert.ErrorIs(t, err, repositories.ErrRefreshReused)
}

func TestUserToken_SingleUseAndExpiry(t *testing.T) {
	pool := testPool(t)
	repo := repositories.NewUserTokenRepository(pool)
	ctx := context.Background()
	uid := newUser(t, pool)

	raw, hash := newToken(t)
	require.NoError(t, repo.Create(ctx, uid, repositories.PurposePasswordReset, hash, time.Hour))
	got, err := repo.Consume(ctx, repositories.PurposePasswordReset, token.HashOpaque(raw))
	require.NoError(t, err)
	assert.Equal(t, uid, got)
	_, err = repo.Consume(ctx, repositories.PurposePasswordReset, token.HashOpaque(raw))
	assert.ErrorIs(t, err, repositories.ErrUserTokenInvalid, "un solo uso")

	// Proposito distinto no sirve.
	raw2, hash2 := newToken(t)
	require.NoError(t, repo.Create(ctx, uid, repositories.PurposeEmailVerify, hash2, time.Hour))
	_, err = repo.Consume(ctx, repositories.PurposePasswordReset, token.HashOpaque(raw2))
	assert.ErrorIs(t, err, repositories.ErrUserTokenInvalid)

	// Caducado.
	raw3, hash3 := newToken(t)
	require.NoError(t, repo.Create(ctx, uid, repositories.PurposePasswordReset, hash3, -time.Minute))
	_, err = repo.Consume(ctx, repositories.PurposePasswordReset, token.HashOpaque(raw3))
	assert.ErrorIs(t, err, repositories.ErrUserTokenInvalid)

	// Un token nuevo invalida el pendiente anterior.
	rawA, hA := newToken(t)
	require.NoError(t, repo.Create(ctx, uid, repositories.PurposeEmailVerify, hA, time.Hour))
	_, hB := newToken(t)
	require.NoError(t, repo.Create(ctx, uid, repositories.PurposeEmailVerify, hB, time.Hour))
	_, err = repo.Consume(ctx, repositories.PurposeEmailVerify, token.HashOpaque(rawA))
	assert.ErrorIs(t, err, repositories.ErrUserTokenInvalid)
}
