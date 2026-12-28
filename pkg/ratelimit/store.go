// Package ratelimit ofrece contadores de ventana fija con tres backends:
// Redis, memoria del proceso y un combinado que usa Redis y cae a memoria si
// Redis no esta disponible. Lo usan el middleware de rate limit y la
// proteccion de login por cuenta.
package ratelimit

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Store es un contador de ventana fija. La ventana empieza en el primer Incr
// de una clave y NO se prolonga con los siguientes: asi un bloqueo nunca dura
// mas que la ventana.
type Store interface {
	// Incr suma 1 a la clave (creandola con TTL=window si no existe) y
	// devuelve el nuevo valor.
	Incr(ctx context.Context, key string, window time.Duration) (int64, error)
	// Get devuelve el valor actual (0 si no existe o ha caducado).
	Get(ctx context.Context, key string) (int64, error)
	// Del elimina la clave.
	Del(ctx context.Context, key string) error
}

// ErrUnavailable indica que el backend no pudo atender la peticion.
var ErrUnavailable = errors.New("ratelimit: backend unavailable")

// --- Memoria ---------------------------------------------------------------

type memEntry struct {
	count   int64
	resetAt time.Time
}

// MemoryStore es un Store en memoria del proceso. Es suficiente como respaldo
// cuando Redis cae: los contadores no se comparten entre instancias.
type MemoryStore struct {
	mu        sync.Mutex
	items     map[string]memEntry
	now       func() time.Time
	lastSweep time.Time
	maxItems  int
}

// NewMemoryStore crea un MemoryStore. maxItems acota la memoria: al superarlo
// se purgan las entradas caducadas y, si sigue lleno, se descartan las
// nuevas claves (fail-closed no es viable sin estado, se prioriza no crecer).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{items: map[string]memEntry{}, now: time.Now, maxItems: 100_000}
}

// SetClock permite inyectar un reloj en tests.
func (m *MemoryStore) SetClock(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

func (m *MemoryStore) sweepLocked(now time.Time) {
	if now.Sub(m.lastSweep) < time.Minute && len(m.items) < m.maxItems {
		return
	}
	for k, v := range m.items {
		if !now.Before(v.resetAt) {
			delete(m.items, k)
		}
	}
	m.lastSweep = now
}

func (m *MemoryStore) Incr(_ context.Context, key string, window time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.sweepLocked(now)
	e, ok := m.items[key]
	if !ok || !now.Before(e.resetAt) {
		if !ok && len(m.items) >= m.maxItems {
			// Lleno incluso tras purgar: no almacenamos, pero contamos 1.
			return 1, nil
		}
		e = memEntry{count: 0, resetAt: now.Add(window)}
	}
	e.count++
	m.items[key] = e
	return e.count, nil
}

func (m *MemoryStore) Get(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.items[key]
	if !ok || !m.now().Before(e.resetAt) {
		return 0, nil
	}
	return e.count, nil
}

func (m *MemoryStore) Del(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, key)
	return nil
}

// --- Redis -----------------------------------------------------------------

var incrScript = redis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 then
    redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return current
`)

// RedisStore es un Store sobre Redis (INCR + PEXPIRE atomico en Lua).
type RedisStore struct {
	rdb     *redis.Client
	timeout time.Duration
}

// NewRedisStore devuelve un Store sobre rdb. rdb puede ser nil: todas las
// operaciones devuelven ErrUnavailable.
func NewRedisStore(rdb *redis.Client) *RedisStore {
	return &RedisStore{rdb: rdb, timeout: 2 * time.Second}
}

func (r *RedisStore) Incr(ctx context.Context, key string, window time.Duration) (int64, error) {
	if r == nil || r.rdb == nil {
		return 0, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	n, err := incrScript.Run(ctx, r.rdb, []string{key}, window.Milliseconds()).Int64()
	if err != nil {
		return 0, ErrUnavailable
	}
	return n, nil
}

func (r *RedisStore) Get(ctx context.Context, key string) (int64, error) {
	if r == nil || r.rdb == nil {
		return 0, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	n, err := r.rdb.Get(ctx, key).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, ErrUnavailable
	}
	return n, nil
}

func (r *RedisStore) Del(ctx context.Context, key string) error {
	if r == nil || r.rdb == nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	if err := r.rdb.Del(ctx, key).Err(); err != nil {
		return ErrUnavailable
	}
	return nil
}

// --- Combinado -------------------------------------------------------------

// FallbackStore usa primary y, si falla, el respaldo en memoria. Nunca falla:
// asi los limites de autenticacion siguen aplicandose aunque Redis caiga.
type FallbackStore struct {
	primary  Store
	fallback *MemoryStore
}

// NewFallbackStore combina primary (normalmente Redis, puede ser nil) con un
// MemoryStore propio.
func NewFallbackStore(primary Store) *FallbackStore {
	return &FallbackStore{primary: primary, fallback: NewMemoryStore()}
}

// Memory expone el respaldo (para tests).
func (f *FallbackStore) Memory() *MemoryStore { return f.fallback }

func (f *FallbackStore) Incr(ctx context.Context, key string, window time.Duration) (int64, error) {
	if f.primary != nil {
		if n, err := f.primary.Incr(ctx, key, window); err == nil {
			return n, nil
		}
	}
	return f.fallback.Incr(ctx, key, window)
}

func (f *FallbackStore) Get(ctx context.Context, key string) (int64, error) {
	if f.primary != nil {
		if n, err := f.primary.Get(ctx, key); err == nil {
			return n, nil
		}
	}
	return f.fallback.Get(ctx, key)
}

func (f *FallbackStore) Del(ctx context.Context, key string) error {
	if f.primary != nil {
		_ = f.primary.Del(ctx, key)
	}
	return f.fallback.Del(ctx, key)
}
