// Package token emite y valida tokens opacos para la API.
//
// Un token es un JWT HS256 firmado cuyo payload solo contiene el email del
// usuario (nunca su id), el tipo (refresh opcional) y la expiracion. El JWT se
// cifra con AES-256-GCM usando una clave derivada de JWT_SECRET, de modo que
// el cliente no puede leer los claims ni manipular el payload sin la clave.
package token

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// AccessTTL es la vida util del access token.
	AccessTTL = time.Hour
	// RefreshTTL es la vida util del refresh token.
	RefreshTTL = 30 * 24 * time.Hour

	// ClaimEmail es el claim que identifica al usuario. No se incluye user_id.
	ClaimEmail = "email"
	// ClaimType distingue refresh tokens del resto.
	ClaimType = "type"
	// TypeRefresh marca un refresh token.
	TypeRefresh = "refresh"
)

var (
	// ErrInvalidToken se devuelve cuando el token no se puede descifrar, la
	// firma no es valida o ha caducado.
	ErrInvalidToken = errors.New("invalid token")
)

// IssueAccessToken construye y cifra un access token para email.
func IssueAccessToken(secret, email string) (string, error) {
	return IssueToken(secret, jwt.MapClaims{
		ClaimEmail: normalizeEmail(email),
		"exp":      time.Now().Add(AccessTTL).Unix(),
	})
}

// IssueRefreshToken construye y cifra un refresh token para email.
func IssueRefreshToken(secret, email string) (string, error) {
	return IssueToken(secret, jwt.MapClaims{
		ClaimEmail: normalizeEmail(email),
		ClaimType:  TypeRefresh,
		"exp":      time.Now().Add(RefreshTTL).Unix(),
	})
}

// IssueToken firma claims con HS256 y devuelve el JWT cifrado en un string
// opaco base64url. El formato es nonce || ciphertext(AES-256-GCM).
func IssueToken(secret string, claims jwt.MapClaims) (string, error) {
	if strings.TrimSpace(secret) == "" {
		return "", errors.New("token: empty secret")
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		return "", fmt.Errorf("token: sign: %w", err)
	}

	block, err := aes.NewCipher(deriveKey(secret))
	if err != nil {
		return "", fmt.Errorf("token: cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("token: gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("token: nonce: %w", err)
	}
	// El nonce va delante del texto cifrado.
	payload := gcm.Seal(nonce, nonce, []byte(signed), nil)
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

// ParseToken descifra un token opaco y valida la firma HS256, la expiracion y
// los claims basicos. Devuelve los claims del JWT.
func ParseToken(secret, raw string) (jwt.MapClaims, error) {
	id, err := DecryptToken(secret, raw)
	if err != nil {
		return nil, err
	}

	parsed, err := jwt.Parse(id, func(t *jwt.Token) (interface{}, error) {
		// Exigir HS256 explicitamente para evitar ataques de confusion de alg.
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok || t.Method.Alg() != "HS256" {
			return nil, jwt.ErrTokenSignatureInvalid
		}
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !parsed.Valid {
		return nil, ErrInvalidToken
	}

	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return nil, ErrInvalidToken
	}
	email, _ := claims[ClaimEmail].(string)
	if strings.TrimSpace(email) == "" {
		return nil, ErrInvalidToken
	}
	// Si el claim viene como valor no-string, rechazarlo.
	if _, isString := claims[ClaimEmail].(string); !isString {
		return nil, ErrInvalidToken
	}
	return claims, nil
}

// DecryptToken descifra el string opaco y devuelve el JWT firmado interno.
// Exportado para tests de bajo nivel; los consumidores deben usar ParseToken.
func DecryptToken(secret, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", ErrInvalidToken
	}
	block, err := aes.NewCipher(deriveKey(secret))
	if err != nil {
		return "", ErrInvalidToken
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrInvalidToken
	}
	if len(payload) < gcm.NonceSize()+gcm.Overhead() {
		return "", ErrInvalidToken
	}
	nonce, ciphertext := payload[:gcm.NonceSize()], payload[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", ErrInvalidToken
	}
	return string(plain), nil
}

func deriveKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// ClaimSession identifica la sesion de servidor a la que pertenece un access
// token. Los tokens antiguos no lo llevan.
const ClaimSession = "sid"

// IssueSessionAccessToken emite un access token ligado a una sesion.
func IssueSessionAccessToken(secret, email, sessionID string) (string, error) {
	return IssueToken(secret, jwt.MapClaims{
		ClaimEmail:   normalizeEmail(email),
		ClaimSession: sessionID,
		"exp":        time.Now().Add(AccessTTL).Unix(),
	})
}

// NewOpaque genera un token aleatorio de 256 bits (base64url) y su hash
// SHA-256 en hexadecimal. Solo el hash se guarda en servidor.
func NewOpaque() (raw, hash string, err error) {
	b := make([]byte, 32)
	if _, err = io.ReadFull(rand.Reader, b); err != nil {
		return "", "", fmt.Errorf("token: random: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, HashOpaque(raw), nil
}

// HashOpaque devuelve el SHA-256 hexadecimal de un token opaco.
func HashOpaque(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
