// Package main is the entry point of the AccessPath API.
//
// @title           AccessPath API
// @version         1.0
// @description     API para gestión de lugares accesibles, reseñas, colecciones y categorías.
//
// @contact.name    AccessPath Team
//
// @host            localhost:8080
// @BasePath        /api/v1
//
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Ingresa el token JWT con el prefijo "Bearer ". Ejemplo: "Bearer eyJhbGci..."
package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"accesspath/db"
	_ "accesspath/docs"
	"accesspath/internal/app"
	"accesspath/internal/config"
	"accesspath/internal/routes"
	"accesspath/pkg/database"
	"accesspath/pkg/mailer"
	"accesspath/pkg/ratelimit"
	"accesspath/pkg/storage"
)

func main() {
	// 1. Cargar configuración
	cfg := config.Load()

	// 0. Configurar logger estructurado (slog).
	//    Dev  → texto con nivel, legible a ojo.
	//    Prod → JSON, una linea por evento, parseable por cualquier colector.
	initLogger(cfg.Env == "production")

	// En produccion rechazamos secretos por defecto o demasiado cortos: la
	// clave de JWT_SECRET tambien cifra los tokens (AES-256-GCM).
	if cfg.Env == "production" {
		secret := strings.TrimSpace(cfg.JWTSecret)
		if len(secret) < 32 ||
			secret == "cambia-esto-en-produccion" || //nolint:gosec // G101: valor de ejemplo que se rechaza
			secret == "cambia-esto-por-un-secreto-seguro" { //nolint:gosec // G101: valor de ejemplo que se rechaza
			log.Fatalf("JWT_SECRET inseguro en produccion: usa un secreto aleatorio de al menos 32 caracteres")
		}
	}

	if _, err := config.ValidateTrustedProxies(cfg.TrustedProxies); err != nil {
		log.Fatalf("%v", err)
	}
	if cfg.Env == "production" {
		for _, o := range cfg.CORSAllowedOrigins {
			if o == "*" {
				log.Fatalf("CORS_ALLOWED_ORIGINS no admite \"*\" en produccion")
			}
		}
	}

	// 2. Migraciones + seed (mecanismo unico, idempotente, valido en bases
	//    nuevas y existentes).
	if cfg.MigrateOnStart {
		mctx, mcancel := context.WithTimeout(context.Background(), 5*time.Minute)
		if err := database.MigrateUp(mctx, cfg.DatabaseURL, db.FS, "migrations"); err != nil {
			log.Fatalf("migraciones: %v", err)
		}
		if err := database.Seed(mctx, cfg.DatabaseURL, db.FS, "dml.sql"); err != nil {
			log.Fatalf("seed: %v", err)
		}
		mcancel()
	}

	// 2b. Conectar a PostgreSQL
	db, err := database.NewPostgresConnection(cfg.DatabaseURL, database.PoolOptions{
		MaxConns:         int32(min(max(cfg.DBMaxConns, 1), 1000)), //nolint:gosec // acotado
		StatementTimeout: cfg.DBStatementTimeout,
	})
	if err != nil {
		log.Fatalf("no se pudo conectar a la base de datos: %v", err)
	}
	defer db.Close()
	log.Println("Conectado a PostgreSQL")

	// 3. Conectar a Redis (opcional, puede ser nil)
	cache := database.NewRedisClient(cfg.RedisURL)
	if cache != nil {
		defer cache.Close()
	}

	// Contadores de limites de autenticacion: Redis con respaldo en memoria.
	authStore := ratelimit.NewFallbackStore(ratelimit.NewRedisStore(cache))

	// Correo: smtp, log (solo desarrollo) o desactivado.
	mail, err := mailer.New(mailer.Config{
		Driver: cfg.MailDriver, Env: cfg.Env, Host: cfg.SMTPHost, Port: cfg.SMTPPort,
		Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.MailFrom,
	})
	if err != nil {
		log.Fatalf("configuracion de correo invalida: %v", err)
	}
	if _, off := mail.(mailer.Noop); off {
		log.Println("AVISO: correo desactivado (MAIL_DRIVER=none); no se enviaran verificaciones ni recuperaciones")
	}

	// 4. Conectar a MinIO
	minioClient, err := storage.NewMinioClient(
		cfg.MinioEndpoint,
		cfg.MinioAccessKey,
		cfg.MinioSecretKey,
		cfg.MinioUseSSL,
	)
	if err != nil {
		log.Fatalf("no se pudo conectar a MinIO: %v", err)
	}
	if err := storage.EnsureBucket(context.Background(), minioClient, cfg.MinioBucket); err != nil {
		log.Fatalf("error al verificar bucket MinIO: %v", err)
	}
	log.Println("Conectado a MinIO")

	// 5. Inicializar handlers (repos + servicios + handlers)
	h := app.BuildHandlers(db, minioClient, cfg, authStore, mail)

	// 6. Montar router
	r := routes.Setup(h, cache, cfg)

	// 7. Configurar servidor HTTP
	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: r,
		// Plazos cortos para todo; PUT /submissions los amplia en su ruta
		// (middleware.ExtendDeadlines) porque sube fotos.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// 8. Arrancar en goroutine para graceful shutdown
	go func() {
		log.Printf("servidor arrancado en el puerto %s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("error al arrancar el servidor: %v", err)
		}
	}()

	// 9. Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("apagando servidor...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("error en el shutdown: %v", err)
	}

	log.Println("servidor apagado correctamente")
}

// initLogger configura el handler por defecto de slog. Ademas redirige la
// salida del package log estandar (log.Printf/log.Println) para que los
// modulos que aun no usan slog se integren en el mismo flujo.
func initLogger(json bool) {
	var h slog.Handler
	if json {
		h = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		})
	} else {
		h = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		})
	}
	logger := slog.New(h)
	slog.SetDefault(logger)

	// Redirige el package log estandar a slog, para no perder los logs de
	// codigo legacy (database, redis, minio, etc).
	slog.SetLogLoggerLevel(slog.LevelInfo)
	log.SetOutput(slogLogWriter{logger})
}

// slogLogWriter implementa io.Writer para que log.Printf pase por slog.
// Cada Write genera una linea a nivel INFO con msg=stdlib.
type slogLogWriter struct{ logger *slog.Logger }

func (w slogLogWriter) Write(p []byte) (int, error) {
	msg := string(p)
	// log.Printf/log.Println anaden \n al final; lo recortamos para no duplicar.
	if n := len(msg); n > 0 && msg[n-1] == '\n' {
		msg = msg[:n-1]
	}
	w.logger.Info("stdlib", slog.String("msg", msg))
	return len(p), nil
}
