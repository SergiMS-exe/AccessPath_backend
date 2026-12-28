package models

import "time"

type User struct {
	ID       int64  `db:"id" json:"id"`
	Code     string `db:"code" json:"code"`
	Username string `db:"username" json:"username"`
	Email    string `db:"email" json:"email"`
	// EmailVerifiedAt es nil hasta que el usuario confirma su correo. Las
	// cuentas existentes no verificadas siguen pudiendo usar la app.
	EmailVerifiedAt *time.Time `db:"email_verified_at" json:"email_verified_at,omitempty"`
	// UsernameDerived: alias antiguo generado desde el email; se propone cambiarlo.
	UsernameDerived bool       `db:"username_derived" json:"alias_needs_review"`
	CreatedAt       time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at" json:"updated_at"`
	DeletedAt       *time.Time `db:"deleted_at" json:"deleted_at,omitempty"`
}

// PublicUser es la vista publica de un usuario (GET /users/:id). Omite datos
// personales como el email para no filtrar PII en un endpoint sin autenticar.
type PublicUser struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}

func (u *User) Public() PublicUser {
	return PublicUser{
		ID:        u.ID,
		Username:  u.Username,
		CreatedAt: u.CreatedAt,
	}
}

type UserWithPassword struct {
	User
	PasswordHash string `db:"password_hash" json:"-"`
}

type CreateUserRequest struct {
	// Username es opcional: si llega vacio se genera a partir del email en el
	// servicio para no obligar al usuario a inventar uno.
	Username string `json:"username" binding:"max=100"`
	Email    string `json:"email" binding:"required,email,max=255"`
	Password string `json:"password" binding:"required,min=10,max=72"`
}

type LoginRequest struct {
	Email    string `json:"email" binding:"required,email,max=255"`
	Password string `json:"password" binding:"required,max=72"`
}

type LoginResponse struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
	User         User   `json:"user"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

// SignupRequest es el body de POST /auth/signup (registro con respuesta neutra).
type SignupRequest struct {
	Email    string `json:"email" binding:"required,email,max=255"`
	Password string `json:"password" binding:"required,min=10,max=72"`
	// Username es opcional; si falta se asigna un alias aleatorio neutro.
	Username string `json:"username" binding:"max=100"`
	// AgeConfirmed: el usuario declara tener al menos 14 anos. Obligatorio.
	AgeConfirmed bool `json:"age_confirmed"`
	// AcceptTerms: acepta terminos y politica de privacidad. Obligatorio.
	AcceptTerms bool `json:"accept_terms"`
	// TermsVersion es la version del texto mostrado (se guarda con la fecha).
	TermsVersion string `json:"terms_version" binding:"max=40"`
}

// ChangePasswordRequest es el body de POST /me/password.
type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password" binding:"required,max=72"`
	NewPassword     string `json:"new_password" binding:"required,min=10,max=72"`
}

// ForgotPasswordRequest es el body de POST /auth/forgot-password.
type ForgotPasswordRequest struct {
	Email string `json:"email" binding:"required,email,max=255"`
}

// ResetPasswordRequest es el body de POST /auth/reset-password.
type ResetPasswordRequest struct {
	Token       string `json:"token" binding:"required,max=200"`
	NewPassword string `json:"new_password" binding:"required,min=10,max=72"`
}

// VerifyEmailRequest es el body de POST /auth/verify-email.
type VerifyEmailRequest struct {
	Token string `json:"token" binding:"required,max=200"`
}

// LogoutRequest es el body de POST /auth/logout.
type LogoutRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

// MessageResponse es una respuesta neutra con un texto para el usuario.
type MessageResponse struct {
	Message string `json:"message"`
}

// TokenPair es el par access + refresh devuelto al refrescar o cambiar la
// contrasena.
type TokenPair struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
}
