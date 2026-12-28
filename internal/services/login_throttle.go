package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"accesspath/pkg/ratelimit"
)

// ErrTooManyAttempts se devuelve cuando el login esta temporalmente limitado.
var ErrTooManyAttempts = errors.New("too many login attempts")

const (
	throttleWindow = 15 * time.Minute
	// Fallos por (cuenta, IP) antes de bloquear esa combinacion.
	throttleAccountIPLimit = 5
	// Fallos por cuenta desde IPs sin login correcto reciente.
	throttleAccountLimit = 20
	// Fallos por IP (todas las cuentas): credential stuffing.
	throttleIPLimit = 30
	// Una IP con login correcto en este plazo se considera "conocida" para la
	// cuenta y no queda afectada por el limite global de cuenta.
	throttleKnownTTL = 30 * 24 * time.Hour
)

// LoginThrottle limita intentos de login fallidos sin permitir que un tercero
// bloquee a otra persona de forma indefinida:
//   - Ventana fija de 15 min que NO se prolonga mientras esta bloqueado.
//   - El limite por cuenta+IP solo afecta al origen que falla.
//   - El limite global de cuenta no se aplica a IPs que ya hicieron login
//     correcto con esa cuenta en los ultimos 30 dias.
//   - Recuperar la contrasena por email nunca pasa por este limite.
type LoginThrottle struct{ store ratelimit.Store }

func NewLoginThrottle(store ratelimit.Store) *LoginThrottle { return &LoginThrottle{store: store} }

func short(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

func (t *LoginThrottle) keys(email, ip string) (acct, acctIP, ipKey, known string) {
	a := short(email)
	return "lt:a:" + a, "lt:ai:" + a + ":" + short(ip), "lt:i:" + short(ip), "lt:ok:" + a + ":" + short(ip)
}

// Check devuelve ErrTooManyAttempts si el intento debe rechazarse.
func (t *LoginThrottle) Check(ctx context.Context, email, ip string) error {
	if t == nil || t.store == nil {
		return nil
	}
	acct, acctIP, ipKey, known := t.keys(email, ip)
	if n, _ := t.store.Get(ctx, acctIP); n >= throttleAccountIPLimit {
		return ErrTooManyAttempts
	}
	if n, _ := t.store.Get(ctx, ipKey); n >= throttleIPLimit {
		return ErrTooManyAttempts
	}
	if n, _ := t.store.Get(ctx, acct); n >= throttleAccountLimit {
		if k, _ := t.store.Get(ctx, known); k == 0 {
			return ErrTooManyAttempts
		}
	}
	return nil
}

// Failure registra un intento fallido.
func (t *LoginThrottle) Failure(ctx context.Context, email, ip string) {
	if t == nil || t.store == nil {
		return
	}
	acct, acctIP, ipKey, _ := t.keys(email, ip)
	for _, k := range []string{acct, acctIP, ipKey} {
		_, _ = t.store.Incr(ctx, k, throttleWindow)
	}
}

// Success limpia los contadores de la combinacion y marca la IP como conocida.
func (t *LoginThrottle) Success(ctx context.Context, email, ip string) {
	if t == nil || t.store == nil {
		return
	}
	_, acctIP, _, known := t.keys(email, ip)
	_ = t.store.Del(ctx, acctIP)
	_, _ = t.store.Incr(ctx, known, throttleKnownTTL)
}
