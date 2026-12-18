package database

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func NewPostgresConnection(databaseURL string) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}

	config.MaxConns = 25
	config.MinConns = 5
	config.MaxConnLifetime = time.Hour
	config.MaxConnIdleTime = 30 * time.Minute

	// Umbrales de similitud de pg_trgm. Son dos y se usan en operadores
	// distintos:
	//
	//   pg_trgm.similarity_threshold      -> operador `%`  (similitud global)
	//   pg_trgm.word_similarity_threshold  -> operador `%>` (similitud por palabra)
	//
	// El buscador usa `%>` (similitud por palabra), asi que el segundo es el
	// que manda. Con el valor por defecto (0.6) se escapan los errores tipograficos
	// habituales ("reacteva" -> "Reactiva Lugones" tiene 0.556); con 0.2 entra
	// mucho ruido (3.618 filas para "reactiva", la mayoria "Restaurante ...").
	// 0.5 es el punto de equilibrio: sigue cogiendo los typos y deja fuera el
	// ruido.
	//
	// El primer umbral se fija en 0.2 para que el operador `%` conserve la
	// semantica que tenia el antiguo `similarity(name, $1) > 0.2`.
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		// La extension pg_trgm ya la crea la migracion (CREATE EXTENSION). No
		// ejecutamos LOAD 'pg_trgm' porque requiere privilegios de superusuario
		// en algunos entornos gestionados; solo fijamos los umbrales.
		_, err := conn.Exec(ctx,
			`SET pg_trgm.similarity_threshold = 0.2;
			 SET pg_trgm.word_similarity_threshold = 0.5;`)
		return err
	}

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}

	return pool, nil
}
