// Package load_test es la prueba de carga local. No se ejecuta en CI: solo
// arranca con LOAD_DATABASE_URL (ver docs/RENDIMIENTO.md) y se niega a usar una
// base cuyo nombre no contenga "load".
//
//nolint:gosec // prueba local: azar no criptografico y peticiones a si misma
package load_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"accesspath/internal/app"
	"accesspath/internal/config"
	"accesspath/internal/routes"
	"accesspath/pkg/database"
	"accesspath/pkg/mailer"
	"accesspath/pkg/ratelimit"
	"accesspath/pkg/storage"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

var cities = [][2]float64{{43.36, -5.85}, {43.54, -5.66}, {40.42, -3.70}, {41.39, 2.17}}

var firstWords = []string{"museo", "cafeteria", "restaurante", "farmacia", "hotel", "biblioteca", "teatro",
	"clinica", "bar", "sidreria", "optica", "taller"}

var secondWords = []string{"", "central", "san juan", "rialto", "norte", "guelu", "covadonga", "oriental"}

func area(path string, half float64) string {
	c := cities[rand.IntN(len(cities))]
	lat, lng := c[0]+rand.Float64()*.08-.04, c[1]+rand.Float64()*.08-.04
	return fmt.Sprintf("%s?min_lat=%.5f&max_lat=%.5f&min_lng=%.5f&max_lng=%.5f",
		path, lat-half, lat+half, lng-half, lng+half)
}

func search() string {
	q := firstWords[rand.IntN(len(firstWords))] + " " + secondWords[rand.IntN(len(secondWords))]
	return "/places/search?q=" + url.QueryEscape(strings.TrimSpace(q))
}

func TestLoad(t *testing.T) {
	dsn := os.Getenv("LOAD_DATABASE_URL")
	if dsn == "" {
		t.Skip("LOAD_DATABASE_URL no definida")
	}
	parsed, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	require.Contains(t, parsed.Database, "load", "la prueba de carga exige una base desechable")
	slog.SetDefault(slog.New(slog.DiscardHandler))

	cfg := config.Load()
	cfg.Env = "production"
	cfg.TrustedProxies = []string{"127.0.0.1/32"} // permite simular una IP por visitante
	pool, err := database.NewPostgresConnection(dsn, database.PoolOptions{
		MaxConns: int32(cfg.DBMaxConns), StatementTimeout: cfg.DBStatementTimeout})
	require.NoError(t, err)
	defer pool.Close()
	minio, err := storage.NewMinioClient("127.0.0.1:1", "x", "x", false) // no se usan fotos
	require.NoError(t, err)

	// Sin Redis: se mide el peor caso, con todas las respuestas calculadas.
	srv := httptest.NewUnstartedServer(routes.Setup(
		app.BuildHandlers(pool, minio, cfg, ratelimit.NewFallbackStore(nil), mailer.Noop{}), nil, cfg))
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 10*time.Second, 10*time.Second
	srv.Start()
	defer srv.Close()

	var minID, maxID int64
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT MIN(id), MAX(id) FROM accesspath.place`).Scan(&minID, &maxID))
	place := func() string { return fmt.Sprintf("/places/%d?submissions_limit=20", minID+rand.Int64N(maxID-minID+1)) }
	popular := fmt.Sprintf("/places/%d?submissions_limit=20", minID)

	mixed := func() string {
		switch n := rand.IntN(100); {
		case n < 10:
			return search()
		case n < 45:
			return area("/places/map", .02)
		case n < 60:
			return "/places?limit=20&offset=" + strconv.Itoa(rand.IntN(200)*20)
		case n < 65:
			return popular
		default:
			return place()
		}
	}

	seconds := 10
	if v, err := strconv.Atoi(os.Getenv("LOAD_SECONDS")); err == nil && v > 0 {
		seconds = v
	}
	run := func(name string, rate int, target func() string) result {
		r := fire(srv.URL+"/api/v1", rate, time.Duration(seconds)*time.Second, target)
		t.Logf("%-22s %4d/s  p50 %5d ms  p95 %5d ms  max %5d ms  ok %6d  503 %5d  otros %d",
			name, rate, r.at(.5).Milliseconds(), r.at(.95).Milliseconds(), r.at(1).Milliseconds(),
			r.ok, r.busy, r.failed)
		return r
	}

	run("calentamiento", 20, mixed)
	r := run("mezcla", 100, mixed)
	require.Zero(t, r.failed+r.busy, "objetivo: sin errores a 100/s")
	require.Less(t, r.at(.95), 300*time.Millisecond, "objetivo: p95 < 300 ms a 100/s")
	run("mezcla", 200, mixed)

	// Avalancha de busquedas: las fichas deben seguir respondiendo.
	var flood sync.WaitGroup
	flood.Go(func() { run("avalancha: buscador", 150, search) })
	cards := run("avalancha: fichas", 50, place)
	flood.Wait()
	require.Zero(t, cards.failed+cards.busy, "la avalancha no debe tumbar las fichas")
	require.Less(t, cards.at(.95), time.Second)
}

type result struct {
	latencies        []time.Duration
	ok, busy, failed int
}

func (r result) at(p float64) time.Duration {
	if len(r.latencies) == 0 {
		return 0
	}
	return r.latencies[int(p*float64(len(r.latencies)-1))]
}

// fire envia peticiones a ritmo constante, sin esperar a las anteriores: si el
// servidor se atasca, la cola crece como con visitantes reales.
func fire(base string, rate int, d time.Duration, target func() string) result {
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 512}}
	defer client.CloseIdleConnections()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out result
	)
	tick := time.NewTicker(time.Second / time.Duration(rate))
	defer tick.Stop()
	for range int(d.Seconds()) * rate {
		<-tick.C
		path := target()
		wg.Go(func() {
			req, err := http.NewRequest(http.MethodGet, base+path, nil)
			if err != nil {
				panic(err)
			}
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("33.%d.%d.%d", rand.IntN(250), rand.IntN(250), 1+rand.IntN(250)))
			start := time.Now()
			status := 0
			if resp, err := client.Do(req); err == nil {
				if _, err = io.Copy(io.Discard, resp.Body); err == nil {
					status = resp.StatusCode
				}
				_ = resp.Body.Close()
			}
			took := time.Since(start)
			mu.Lock()
			defer mu.Unlock()
			out.latencies = append(out.latencies, took)
			switch status {
			case http.StatusOK:
				out.ok++
			case http.StatusServiceUnavailable:
				out.busy++
			default:
				out.failed++
			}
		})
	}
	wg.Wait()
	slices.Sort(out.latencies)
	return out
}
