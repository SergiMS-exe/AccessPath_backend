package models

import "time"

// ReportRequest es el body de POST /reports.
type ReportRequest struct {
	TargetType string `json:"target_type" binding:"required,oneof=comment photo place"`
	TargetID   int64  `json:"target_id" binding:"required,gt=0"`
	Reason     string `json:"reason" binding:"required,oneof=inapropiado datos_personales falso spam otro"`
	Details    string `json:"details" binding:"max=500"`
}

// ReportView es una denuncia en la cola de moderacion.
type ReportView struct {
	ID          int64     `db:"id" json:"id"`
	TargetType  string    `db:"target_type" json:"target_type"`
	TargetID    int64     `db:"target_id" json:"target_id"`
	Reason      string    `db:"reason" json:"reason"`
	Details     *string   `db:"details" json:"details,omitempty"`
	Status      string    `db:"status" json:"status"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
	PlaceID     *int64    `db:"place_id" json:"place_id,omitempty"`
	Summary     *string   `db:"summary" json:"summary,omitempty"`
	ReportCount int       `db:"report_count" json:"report_count"`
}

// ResolveReportRequest es el body de POST /moderation/reports/:id/resolve.
type ResolveReportRequest struct {
	Action string `json:"action" binding:"required,oneof=hide dismiss"`
	Note   string `json:"note" binding:"max=500"`
}

// PlaceDecisionRequest es el body de POST /moderation/places/:id/decision.
type PlaceDecisionRequest struct {
	Decision string `json:"decision" binding:"required,oneof=verify reject"`
	Note     string `json:"note" binding:"max=500"`
}

// PendingPlace es un lugar pendiente de verificar.
type PendingPlace struct {
	ID        int64     `db:"id" json:"id"`
	Name      string    `db:"name" json:"name"`
	Address   *string   `db:"address" json:"address,omitempty"`
	Latitude  float64   `db:"latitude" json:"latitude"`
	Longitude float64   `db:"longitude" json:"longitude"`
	Source    string    `db:"source" json:"source"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// ModerationActionView es una entrada del registro de decisiones.
type ModerationActionView struct {
	ID          int64     `db:"id" json:"id"`
	ModeratorID *int64    `db:"moderator_id" json:"moderator_id,omitempty"`
	Action      string    `db:"action" json:"action"`
	TargetType  string    `db:"target_type" json:"target_type"`
	TargetID    int64     `db:"target_id" json:"target_id"`
	ReportID    *int64    `db:"report_id" json:"report_id,omitempty"`
	Note        *string   `db:"note" json:"note,omitempty"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
}

// BlockRequest es el body de POST /me/blocks: se bloquea al autor de una
// valoracion sin que el cliente conozca su identificador.
type BlockRequest struct {
	SubmissionID int64 `json:"submission_id" binding:"required,gt=0"`
}

// BlockedUser es un usuario bloqueado (solo alias, nunca email).
type BlockedUser struct {
	UserID    int64     `db:"user_id" json:"user_id"`
	Username  string    `db:"username" json:"username"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// DeleteAccountRequest es el body de DELETE /me/account.
type DeleteAccountRequest struct {
	Password string `json:"password" binding:"required,max=72"`
}

// AliasRequest es el body de PUT /me/alias.
type AliasRequest struct {
	Alias string `json:"alias" binding:"required,min=3,max=40"`
}
