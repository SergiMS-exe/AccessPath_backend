package models

import "time"

// Submission es la valoracion VIVA de un usuario sobre un lugar. Unica por
// (user, place); nace al pulsar "Quiero valorar" y se edita con el tiempo. El
// comentario y las fotos son opcionales; las contribuciones cuelgan de ella.
type Submission struct {
	ID        int64      `db:"id" json:"id"`
	Code      string     `db:"code" json:"code"`
	UserID    int64      `db:"user_id" json:"user_id,omitempty"`
	PlaceID   int64      `db:"place_id" json:"place_id"`
	Comment   *string    `db:"comment" json:"comment,omitempty"`
	CreatedAt time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt time.Time  `db:"updated_at" json:"updated_at"`
	DeletedAt *time.Time `db:"deleted_at" json:"deleted_at,omitempty"`
}

// SubmissionWithDetails aniade el autor y las fotos para "que cuenta la gente".
type SubmissionWithDetails struct {
	Submission
	Username string `db:"username" json:"username"`
	// IsMine indica que la valoracion es del usuario autenticado.
	IsMine bool    `db:"-" json:"is_mine,omitempty"`
	Photos []Photo `db:"-" json:"photos"`
}

// SubmissionPage pide una pagina de valoraciones, de la mas reciente a la mas
// antigua. BeforeID es el id de la ultima recibida (0 = primera pagina).
type SubmissionPage struct {
	Limit    int
	BeforeID int64
}

// SubmissionRequest es el body de PUT /submissions. user_id sale del token.
// Publica en UNA operacion respuestas, comentario y fotos:
//   - comment ausente (null) = no cambia; "" (vacio o solo espacios) = se borra.
//   - answers: respuestas a criterios (misma logica que POST /contributions).
//   - photos: fotos nuevas en base64 con etiqueta, descripcion y client_id.
//   - photo_updates: cambia etiqueta/descripcion de fotos propias.
//   - delete_photo_ids: borra fotos propias.
//
// Los clientes antiguos (solo place_id + comment + photos) siguen funcionando.
type SubmissionRequest struct {
	PlaceID        int64         `json:"place_id" binding:"required"`
	Comment        *string       `json:"comment"`
	Photos         []PhotoInput  `json:"photos"`
	Answers        []AnswerInput `json:"answers"`
	PhotoUpdates   []PhotoUpdate `json:"photo_updates"`
	DeletePhotoIDs []int64       `json:"delete_photo_ids"`
}

// AnswerInput es una respuesta dentro de PUT /submissions.
type AnswerInput struct {
	CriterionID    int64 `json:"criterion_id" binding:"required"`
	AnswerOptionID int64 `json:"answer_option_id" binding:"required"`
}

// PhotoInput es una foto en base64. Label (o el antiguo suggested_slot) es una
// de: entrada, aseo, rampa, ascensor, interior, otra.
type PhotoInput struct {
	Data           string  `json:"data" binding:"required"` // base64
	ContributionID *int64  `json:"contribution_id"`
	SuggestedSlot  *string `json:"suggested_slot"`
	Label          *string `json:"label"`
	Description    *string `json:"description"`
	ClientID       string  `json:"client_id" binding:"max=64"`
}

// PhotoUpdate cambia metadatos de una foto propia.
type PhotoUpdate struct {
	ID          int64   `json:"id" binding:"required"`
	Label       *string `json:"label"`
	Description *string `json:"description"`
}

// MyAnswer es una respuesta viva del usuario en el lugar.
type MyAnswer struct {
	ContributionID int64     `db:"contribution_id" json:"contribution_id"`
	CriterionID    int64     `db:"criterion_id" json:"criterion_id"`
	CriterionKey   string    `db:"criterion_key" json:"criterion_key"`
	AnswerOptionID int64     `db:"answer_option_id" json:"answer_option_id"`
	Label          string    `db:"label" json:"label"`
	Outcome        string    `db:"outcome" json:"outcome"`
	UpdatedAt      time.Time `db:"updated_at" json:"updated_at"`
}

// MySubmission es la valoracion del usuario autenticado en un lugar:
// respuestas, comentario y fotos. Identificada por user_id (nunca por username).
type MySubmission struct {
	Submission
	Answers []MyAnswer `json:"answers"`
	Photos  []Photo    `json:"photos"`
}
