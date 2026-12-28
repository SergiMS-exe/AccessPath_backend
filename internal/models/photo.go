package models

import "time"

// Photo pertenece a una submission; contribution_id es opcional (evidencia de
// un hecho concreto). suggested_slot marca en que contexto mostrarla.
type Photo struct {
	ID             int64   `db:"id" json:"id"`
	Code           string  `db:"code" json:"code"`
	SubmissionID   int64   `db:"submission_id" json:"submission_id"`
	ContributionID *int64  `db:"contribution_id" json:"contribution_id,omitempty"`
	URL            string  `db:"url" json:"url"`
	ObjectKey      *string `db:"object_key" json:"object_key,omitempty"`
	SuggestedSlot  *string `db:"suggested_slot" json:"suggested_slot,omitempty"`
	// Description es el texto alternativo opcional que escribe el autor.
	Description *string `db:"description" json:"description,omitempty"`
	// ClientID identifica la foto en el cliente para que un reintento no la
	// duplique. Solo lo ve su autor.
	ClientID *string `db:"client_id" json:"-"`
	// ThumbURL es la miniatura; vacia en fotos antiguas (usar URL).
	ThumbURL       *string    `db:"thumb_url" json:"thumb_url,omitempty"`
	ThumbObjectKey *string    `db:"thumb_object_key" json:"-"`
	CreatedAt      time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at" json:"updated_at"`
	DeletedAt      *time.Time `db:"deleted_at" json:"deleted_at,omitempty"`
}
