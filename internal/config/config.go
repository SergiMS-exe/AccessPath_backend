package config

import (
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Port        string
	DatabaseURL string
	RedisURL    string
	JWTSecret   string
	Env         string

	MinioEndpoint  string
	MinioAccessKey string
	MinioSecretKey string
	MinioBucket    string
	MinioUseSSL    bool
	// Base URL publica (resoluble desde el cliente movil) para servir las fotos,
	// p.ej. https://cdn.example.com via Caddy. Vacio => se usa el endpoint interno
	// de MinIO (solo valido en desarrollo local).
	MinioPublicBaseURL string

	// PlacesLinkTimeout y PlacesLinkMaxRedirects acotan la resolucion de
	// enlaces de Google Maps (timeout por peticion y saltos maximos).
	PlacesLinkTimeout      time.Duration
	PlacesLinkMaxRedirects int

	// Rendimiento: tamano del pool, tope por consulta SQL y proteccion del
	// buscador (peticiones simultaneas y tiempo maximo de cada una).
	DBMaxConns          int
	DBStatementTimeout  time.Duration
	SearchMaxConcurrent int
	SearchTimeout       time.Duration

	Accessibility *AccessibilityThresholds
	// Needs define los criterios imprescindibles por defecto de cada necesidad.
	Needs *NeedsConfig

	// TrustedProxies son IPs/CIDR de los proxies inversos cuyas cabeceras
	// X-Forwarded-For se aceptan. Vacio => no se confia en ninguno. Nunca se
	// aceptan rangos que cubran todo Internet (0.0.0.0/0, ::/0).
	TrustedProxies []string
	// CORSAllowedOrigins lista los origenes web permitidos (exactos).
	CORSAllowedOrigins []string
	// SwaggerEnabled expone /swagger. Por defecto solo fuera de produccion.
	SwaggerEnabled bool
	// WebBaseURL es la URL publica de la web (enlaces de los correos).
	WebBaseURL string

	// Correo. MailDriver: smtp | log | none. Vacio => log en desarrollo y
	// none en produccion. El driver log se rechaza en produccion.
	MailDriver   string
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	MailFrom     string

	// LegacyRegisterEnabled mantiene POST /auth/register (con 409 si el email
	// existe) para las versiones moviles ya instaladas.
	LegacyRegisterEnabled bool
	// LegacyRefreshEnabled acepta una vez los refresh tokens JWT antiguos
	// (sin estado) y los canjea por uno nuevo almacenado en servidor.
	LegacyRefreshEnabled bool

	// MigrateOnStart aplica las migraciones (y el seed idempotente) al arrancar.
	MigrateOnStart bool
	// LogRetentionDays documenta/configura la retencion de logs de aplicacion.
	LogRetentionDays int
}

func Load() *Config {
	if err := godotenv.Load(); err != nil {
		log.Println("no se encontró .env, usando variables del sistema")
	}

	// Aceptamos APP_ENV (usado por docker-compose/.env y main) y ENV (legacy).
	env := getEnv("APP_ENV", getEnv("ENV", "development"))
	// MinIO: aceptamos tanto MINIO_ACCESS_KEY/SECRET_KEY como los nombres
	// habituales MINIO_ROOT_USER/PASSWORD.
	minioAccess := getEnv("MINIO_ACCESS_KEY", getEnv("MINIO_ROOT_USER", "minioadmin"))
	minioSecret := getEnv("MINIO_SECRET_KEY", getEnv("MINIO_ROOT_PASSWORD", "minioadmin"))

	return &Config{
		Port:        getEnv("PORT", "8080"),
		DatabaseURL: getEnv("DATABASE_URL", "postgres://user:pass@localhost:5432/accesspath?sslmode=disable"),
		RedisURL:    getEnv("REDIS_URL", "redis://localhost:6379"),
		JWTSecret:   getEnv("JWT_SECRET", "cambia-esto-en-produccion"),
		Env:         env,

		MinioEndpoint:      getEnv("MINIO_ENDPOINT", "localhost:9000"),
		MinioAccessKey:     minioAccess,
		MinioSecretKey:     minioSecret,
		MinioBucket:        getEnv("MINIO_BUCKET", "accesspath"),
		MinioUseSSL:        getEnv("MINIO_USE_SSL", "false") == "true",
		MinioPublicBaseURL: getEnv("MINIO_PUBLIC_BASE_URL", ""),

		PlacesLinkTimeout:      getEnvDuration("PLACES_LINK_TIMEOUT", 5*time.Second),
		PlacesLinkMaxRedirects: getEnvInt("PLACES_LINK_MAX_REDIRECTS", 3),

		DBMaxConns:          getEnvInt("DB_MAX_CONNS", 25),
		DBStatementTimeout:  getEnvDuration("DB_STATEMENT_TIMEOUT", 8*time.Second),
		SearchMaxConcurrent: getEnvInt("SEARCH_MAX_CONCURRENT", 8),
		SearchTimeout:       getEnvDuration("SEARCH_TIMEOUT", 3*time.Second),

		Accessibility: LoadAccessibilityThresholds(getEnv("ACCESSIBILITY_CONFIG_PATH", "config/accessibility.json")),
		Needs:         LoadNeedsConfig(getEnv("NEEDS_CONFIG_PATH", "config/needs.json")),

		TrustedProxies:     splitList(os.Getenv("TRUSTED_PROXIES")),
		CORSAllowedOrigins: splitList(os.Getenv("CORS_ALLOWED_ORIGINS")),
		SwaggerEnabled:     getEnvBool("SWAGGER_ENABLED", env != "production"),
		WebBaseURL:         strings.TrimRight(getEnv("WEB_BASE_URL", "http://localhost:4200"), "/"),

		MailDriver:   strings.ToLower(getEnv("MAIL_DRIVER", "")),
		SMTPHost:     getEnv("SMTP_HOST", ""),
		SMTPPort:     getEnvInt("SMTP_PORT", 587),
		SMTPUsername: getEnv("SMTP_USERNAME", ""),
		SMTPPassword: getEnv("SMTP_PASSWORD", ""),
		MailFrom:     getEnv("MAIL_FROM", ""),

		LegacyRegisterEnabled: getEnvBool("LEGACY_REGISTER_ENABLED", true),
		LegacyRefreshEnabled:  getEnvBool("LEGACY_REFRESH_ENABLED", true),
		MigrateOnStart:        getEnvBool("MIGRATE_ON_START", true),
		LogRetentionDays:      getEnvInt("LOG_RETENTION_DAYS", 30),
	}
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func getEnvBool(key string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "si":
		return true
	case "0", "false", "no":
		return false
	}
	return fallback
}

// ValidateTrustedProxies comprueba que cada entrada sea una IP o CIDR valida y
// que ninguna cubra todo Internet. Devuelve la lista normalizada.
func ValidateTrustedProxies(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, e := range list {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if ip := net.ParseIP(e); ip != nil {
			out = append(out, e)
			continue
		}
		_, n, err := net.ParseCIDR(e)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: entrada invalida %q", e)
		}
		if ones, _ := n.Mask.Size(); ones == 0 {
			return nil, fmt.Errorf("TRUSTED_PROXIES: %q confiaria en todos los origenes", e)
		}
		out = append(out, e)
	}
	return out, nil
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if val := os.Getenv(key); val != "" {
		if n, err := strconv.Atoi(val); err == nil {
			return n
		}
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if val := os.Getenv(key); val != "" {
		if d, err := time.ParseDuration(val); err == nil {
			return d
		}
	}
	return fallback
}
