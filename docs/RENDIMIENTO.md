# Rendimiento y prueba de carga

## Que protege a la API

| Mecanismo | Donde | Ajuste |
|---|---|---|
| Buscador con candidatos acotados | `pkg/textsearch` | constantes del paquete |
| Busquedas simultaneas (el resto espera 1 s y recibe 503 + `Retry-After`) | `middleware.ConcurrencyLimit` | `SEARCH_MAX_CONCURRENT` (8) |
| Tiempo maximo de una busqueda | `middleware.RequestTimeout` | `SEARCH_TIMEOUT` (3s) |
| Tiempo maximo de una consulta SQL | `pkg/database` | `DB_STATEMENT_TIMEOUT` (8s) |
| Conexiones a PostgreSQL | `pkg/database` | `DB_MAX_CONNS` (25) |
| Cache de busquedas en Redis (60 s) | `middleware.CacheSearch` | - |
| Guardados con fotos simultaneos | `SubmissionService` | `limits.MaxPhotoSaves` (3) |
| Plazo de subida de `PUT /submissions` | `middleware.ExtendDeadlines` | `limits.UploadTimeout` (2 min) |

Si el cliente se desconecta o vence el plazo, la consulta se cancela tambien en
PostgreSQL. Un plazo vencido responde 503 (reintentable), nunca 401 ni 500.

## Valoraciones paginadas

- `GET /places/:id?submissions_limit=20` incluye las 20 mas recientes y
  `submissions_total`.
- `GET /places/:id/submissions?limit=20&before_id=<ultimo id>` da las siguientes.
- Sin esos parametros (apps ya instaladas) se devuelven como mucho las 200 mas
  recientes.

## Prueba de carga

Solo en local, contra una base **desechable** cuyo nombre contenga `load`:

```bash
createdb accesspath_load
psql accesspath_load -c 'ALTER DATABASE accesspath_load SET search_path = accesspath, geo, public'
export LOAD_DATABASE_URL='postgres://USER:PASS@localhost:5432/accesspath_load?sslmode=disable'
DATABASE_URL="$LOAD_DATABASE_URL" go run ./cmd/migrate up
DATABASE_URL="$LOAD_DATABASE_URL" go run ./cmd/migrate seed
psql "$LOAD_DATABASE_URL" -v ON_ERROR_STOP=1 -f tests/load/seed.sql
go test ./tests/load -run TestLoad -v -count=1
```

Falla si con trafico mixto a 100 peticiones/s hay algun error o el p95 llega a
300 ms, o si una avalancha de busquedas impide abrir fichas. `LOAD_SECONDS`
cambia la duracion de cada tramo (10).

Resultados sin Redis, en 4 nucleos compartidos por la API, PostgreSQL y el
generador, con los datos de `seed.sql` y los indices de la migracion 25:

| Tramo | Antes | Despues |
|---|---|---|
| Mezcla a 100/s, p95 | 3.876 ms | 89 ms |
| Mezcla a 200/s, p95 | 15.056 ms, 51 % de fallos | 88 ms, sin fallos |
| Fichas durante una avalancha de 150 busquedas/s | 98 % de fallos | p95 12 ms, sin fallos |

Durante la avalancha, la mayoria de las busquedas reciben un 503: es lo
esperado, porque se supera a proposito lo que la maquina puede calcular.
