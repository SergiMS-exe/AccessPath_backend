package fakes

import (
	"context"
	"errors"
	"sync"
	"time"

	"accesspath/internal/repositories"
	"accesspath/pkg/mailer"
)

// RepoSession es un stub de repositories.SessionRepository.
type RepoSession struct {
	CreateSessionFn  func(ctx context.Context, userID int64, hash string) (string, error)
	RotateFn         func(ctx context.Context, hash, newHash string) (*repositories.RefreshClaim, error)
	AdoptLegacyFn    func(ctx context.Context, userID int64, legacyHash, newHash string) (string, error)
	RevokeByTokenFn  func(ctx context.Context, hash string) error
	RevokeAllFn      func(ctx context.Context, userID int64, reason string) error
	IsActiveFn       func(ctx context.Context, sid string) (bool, error)
	RevokedAllReason []string
}

func (f *RepoSession) CreateSession(ctx context.Context, userID int64, hash string, _, _ time.Duration) (string, error) {
	if f.CreateSessionFn != nil {
		return f.CreateSessionFn(ctx, userID, hash)
	}
	return "sid-1", nil
}
func (f *RepoSession) Rotate(ctx context.Context, hash, newHash string, _, _ time.Duration) (*repositories.RefreshClaim, error) {
	if f.RotateFn != nil {
		return f.RotateFn(ctx, hash, newHash)
	}
	return nil, errors.New("RepoSession.Rotate not stubbed")
}
func (f *RepoSession) AdoptLegacy(ctx context.Context, userID int64, legacyHash, newHash string, _, _, _ time.Duration) (string, error) {
	if f.AdoptLegacyFn != nil {
		return f.AdoptLegacyFn(ctx, userID, legacyHash, newHash)
	}
	return "", errors.New("RepoSession.AdoptLegacy not stubbed")
}
func (f *RepoSession) RevokeByToken(ctx context.Context, hash string) error {
	if f.RevokeByTokenFn != nil {
		return f.RevokeByTokenFn(ctx, hash)
	}
	return nil
}
func (f *RepoSession) RevokeAllForUser(ctx context.Context, userID int64, reason string) error {
	f.RevokedAllReason = append(f.RevokedAllReason, reason)
	if f.RevokeAllFn != nil {
		return f.RevokeAllFn(ctx, userID, reason)
	}
	return nil
}
func (f *RepoSession) IsActive(ctx context.Context, sid string) (bool, error) {
	if f.IsActiveFn != nil {
		return f.IsActiveFn(ctx, sid)
	}
	return true, nil
}
func (f *RepoSession) PurgeExpired(context.Context, time.Duration) (int64, error) { return 0, nil }

// RepoUserToken es un stub de repositories.UserTokenRepository.
type RepoUserToken struct {
	mu        sync.Mutex
	Created   map[string]string // purpose -> hash
	ConsumeFn func(ctx context.Context, purpose, hash string) (int64, error)
}

func (f *RepoUserToken) Create(_ context.Context, _ int64, purpose, hash string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Created == nil {
		f.Created = map[string]string{}
	}
	f.Created[purpose] = hash
	return nil
}
func (f *RepoUserToken) Consume(ctx context.Context, purpose, hash string) (int64, error) {
	if f.ConsumeFn != nil {
		return f.ConsumeFn(ctx, purpose, hash)
	}
	return 0, repositories.ErrUserTokenInvalid
}

// MailBox captura los correos enviados.
type MailBox struct {
	C chan mailer.Message
}

func NewMailBox() *MailBox { return &MailBox{C: make(chan mailer.Message, 10)} }
func (m *MailBox) Send(_ context.Context, msg mailer.Message) error {
	m.C <- msg
	return nil
}

// Next espera un correo hasta el timeout.
func (m *MailBox) Next(d time.Duration) (mailer.Message, bool) {
	select {
	case msg := <-m.C:
		return msg, true
	case <-time.After(d):
		return mailer.Message{}, false
	}
}
