package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"accesspath/pkg/ratelimit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMemoryStore_FixedWindowNotExtended(t *testing.T) {
	s := ratelimit.NewMemoryStore()
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	ctx := context.Background()

	for i := int64(1); i <= 3; i++ {
		n, err := s.Incr(ctx, "k", time.Minute)
		require.NoError(t, err)
		assert.Equal(t, i, n)
	}
	now = now.Add(59 * time.Second)
	n, _ := s.Incr(ctx, "k", time.Minute)
	assert.Equal(t, int64(4), n, "sigue en la misma ventana")
	now = now.Add(2 * time.Second)
	n, _ = s.Incr(ctx, "k", time.Minute)
	assert.Equal(t, int64(1), n, "la ventana no se prolonga con los intentos")
}

func TestMemoryStore_GetAndDel(t *testing.T) {
	s := ratelimit.NewMemoryStore()
	ctx := context.Background()
	_, _ = s.Incr(ctx, "k", time.Minute)
	n, _ := s.Get(ctx, "k")
	assert.Equal(t, int64(1), n)
	require.NoError(t, s.Del(ctx, "k"))
	n, _ = s.Get(ctx, "k")
	assert.Equal(t, int64(0), n)
}

func TestFallbackStore_UsesMemoryWhenRedisUnavailable(t *testing.T) {
	// RedisStore sin cliente => siempre ErrUnavailable (como si Redis cayera).
	s := ratelimit.NewFallbackStore(ratelimit.NewRedisStore(nil))
	ctx := context.Background()
	for i := int64(1); i <= 3; i++ {
		n, err := s.Incr(ctx, "k", time.Minute)
		require.NoError(t, err, "el respaldo nunca falla")
		assert.Equal(t, i, n)
	}
	n, err := s.Get(ctx, "k")
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)
}
