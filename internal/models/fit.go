package models

import "time"

// Resultados de "Apto para mi". Nunca se usa lenguaje medico ni se promete
// accesibilidad: es "segun lo que cuenta la comunidad".
const (
	FitNoEncaja     = "no_encaja"
	FitFaltanDatos  = "faltan_datos"
	FitConReservas  = "con_reservas"
	FitEncaja       = "encaja"
	LevelEssential  = "imprescindible"
	LevelPreferred  = "preferible"
	LevelNotAffects = "no_afecta"
)

// FitItem es un criterio considerado en el resultado.
type FitItem struct {
	CriterionKey string             `json:"criterion_key"`
	Prompt       string             `json:"prompt"`
	ShortLabel   string             `json:"short_label"`
	Level        string             `json:"level"` // imprescindible | preferible
	State        AccessibilityState `json:"state"`
	NDefined     int                `json:"n_defined"`
}

// FitResult es el resultado personalizado de un lugar para un usuario.
type FitResult struct {
	PlaceID int64 `json:"place_id,omitempty"`
	// Available es false si no hay consentimiento vigente o perfil.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"` // no_consent | no_profile
	Result    string `json:"result,omitempty"`
	Label     string `json:"label,omitempty"`
	// Met: imprescindibles/preferibles en verde. Failed: en rojo (o amarillo
	// que da reservas). Unconfirmed: sin datos. NotApplicable: dependientes
	// que no aplican (no cuentan como falta de datos).
	Met           []FitItem `json:"met"`
	Failed        []FitItem `json:"failed"`
	Reservations  []FitItem `json:"reservations"`
	Unconfirmed   []FitItem `json:"unconfirmed"`
	NotApplicable []FitItem `json:"not_applicable"`
	// Confirmations es el mayor numero de respuestas definidas entre los
	// criterios considerados; LastDataAt, la fecha del dato mas reciente.
	Confirmations int        `json:"confirmations"`
	LastDataAt    *time.Time `json:"last_data_at,omitempty"`
	Disclaimer    string     `json:"disclaimer,omitempty"`
}

// PriorityItem es un criterio con su prioridad para el usuario.
type PriorityItem struct {
	CriterionKey string `json:"criterion_key"`
	Prompt       string `json:"prompt"`
	Level        string `json:"level"`   // vigente: imprescindible | preferible | no_afecta
	Default      string `json:"default"` // el de serie segun sus necesidades
	Custom       bool   `json:"custom"`
}

// PrioritiesResponse es GET /me/profile/priorities.
type PrioritiesResponse struct {
	Items []PriorityItem `json:"items"`
}

// SetPriorityRequest es PUT /me/profile/priorities.
type SetPriorityRequest struct {
	CriterionKey string `json:"criterion_key" binding:"required,max=100"`
	Level        string `json:"level" binding:"required,oneof=imprescindible preferible no_afecta"`
}
