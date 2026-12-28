package repositories

import (
	"context"

	"accesspath/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// UserRepository define las operaciones del repositorio de usuarios que
// pueden invocar los servicios. La implementacion concreta (pgUserRepository)
// vive en este mismo paquete pero es privada; los servicios reciben el
// interface, lo que permite sustituirla en tests.
type UserRepository interface {
	FindByID(ctx context.Context, id int64) (*models.User, error)
	FindByCode(ctx context.Context, code string) (*models.User, error)
	FindByEmail(ctx context.Context, email string) (*models.UserWithPassword, error)
	Create(ctx context.Context, req models.CreateUserRequest, passwordHash string) (*models.User, error)
	Delete(ctx context.Context, id int64) error
	// UpdatePasswordHash fija el hash y password_changed_at.
	UpdatePasswordHash(ctx context.Context, id int64, hash string) error
	// MarkEmailVerified fija email_verified_at si aun no lo estaba.
	MarkEmailVerified(ctx context.Context, id int64) error
	// RecordSignupConsent guarda la version de los terminos aceptados y la
	// declaracion de edad minima, con la fecha actual.
	RecordSignupConsent(ctx context.Context, id int64, termsVersion string) error
}

type pgUserRepository struct {
	db *pgxpool.Pool
}

func NewUserRepository(db *pgxpool.Pool) UserRepository {
	return &pgUserRepository{db: db}
}

// Compile-time check: la implementacion concreta satisface el interface.
var _ UserRepository = (*pgUserRepository)(nil)

func (r *pgUserRepository) FindByID(ctx context.Context, id int64) (*models.User, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, code, username, email, email_verified_at, username_derived, created_at, updated_at, deleted_at
		 FROM "user" WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return nil, err
	}
	user, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.User])
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (r *pgUserRepository) FindByCode(ctx context.Context, code string) (*models.User, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, code, username, email, email_verified_at, username_derived, created_at, updated_at, deleted_at
		 FROM "user" WHERE code = $1 AND deleted_at IS NULL`, code)
	if err != nil {
		return nil, err
	}
	user, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.User])
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (r *pgUserRepository) FindByEmail(ctx context.Context, email string) (*models.UserWithPassword, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, code, username, email, email_verified_at, username_derived, password_hash, created_at, updated_at, deleted_at
		 FROM "user" WHERE email = $1 AND deleted_at IS NULL`, email)
	if err != nil {
		return nil, err
	}
	user, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.UserWithPassword])
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (r *pgUserRepository) Create(ctx context.Context, req models.CreateUserRequest, passwordHash string) (*models.User, error) {
	rows, err := r.db.Query(ctx,
		`INSERT INTO "user" (username, email, password_hash)
		 VALUES ($1, $2, $3)
		 RETURNING id, code, username, email, email_verified_at, username_derived, created_at, updated_at, deleted_at`,
		req.Username, req.Email, passwordHash)
	if err != nil {
		return nil, err
	}
	user, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[models.User])
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (r *pgUserRepository) Delete(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx,
		`UPDATE "user" SET deleted_at = NOW() WHERE id = $1`, id)
	return err
}

func (r *pgUserRepository) UpdatePasswordHash(ctx context.Context, id int64, hash string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE "user" SET password_hash = $2, password_changed_at = NOW(), updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL`, id, hash)
	return err
}

func (r *pgUserRepository) MarkEmailVerified(ctx context.Context, id int64) error {
	_, err := r.db.Exec(ctx,
		`UPDATE "user" SET email_verified_at = COALESCE(email_verified_at, NOW()), updated_at = NOW()
		 WHERE id = $1 AND deleted_at IS NULL`, id)
	return err
}

func (r *pgUserRepository) RecordSignupConsent(ctx context.Context, id int64, termsVersion string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE "user" SET terms_accepted_at = NOW(), terms_version = $2, age_confirmed_at = NOW()
		 WHERE id = $1`, id, termsVersion)
	return err
}
