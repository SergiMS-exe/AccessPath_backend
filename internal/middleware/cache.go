package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// defaultCacheTTL es corto a proposito: los datos de accesibilidad cambian con
// las contribuciones y no queremos servir estados antiguos mucho tiempo.
const defaultCacheTTL = 30 * time.Second

// searchCacheTTL es mayor: el catalogo solo cambia con cada importacion.
const searchCacheTTL = time.Minute

// cachedResponse es lo que se guarda en Redis: status + cuerpo JSON crudo.
type cachedResponse struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// Cache cachea respuestas GET 200 exitosas (JSON) durante defaultCacheTTL.
// La key incluye el prefijo y la URL completa con query string. Solo se cachea
// cuando el handler responde 200 con Content-Type JSON y un envelope valido.
func Cache(client *redis.Client, prefix string) gin.HandlerFunc {
	return cacheWith(client, prefix, defaultCacheTTL, CanonicalRequestURI)
}

// CacheSearch cachea el buscador. La respuesta no depende de quien pregunta,
// asi que la clave ignora `session` y las diferencias de mayusculas y espacios.
func CacheSearch(client *redis.Client) gin.HandlerFunc {
	return cacheWith(client, "search", searchCacheTTL, func(u *url.URL) string {
		q := u.Query()
		q.Del("session")
		q.Set("q", strings.ToLower(strings.Join(strings.Fields(q.Get("q")), " ")))
		return CanonicalRequestURI(&url.URL{Path: u.Path, RawQuery: q.Encode()})
	})
}

func cacheWith(client *redis.Client, prefix string, ttl time.Duration, uri func(*url.URL) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if client == nil || c.Request.Method != "GET" {
			c.Next()
			return
		}

		key := prefix + ":" + hashKey(uri(c.Request.URL))

		if raw, err := client.Get(c.Request.Context(), key).Result(); err == nil {
			var cached cachedResponse
			if json.Unmarshal([]byte(raw), &cached) == nil && len(cached.Body) > 0 {
				c.Data(cached.Status, "application/json; charset=utf-8", []byte(cached.Body))
				c.Abort()
				return
			}
		}

		writer := &cacheWriter{ResponseWriter: c.Writer, body: &bytes.Buffer{}}
		c.Writer = writer
		c.Next()

		status := writer.Status()
		contentType := writer.Header().Get("Content-Type")
		body := writer.body.Bytes()
		if status != 200 || len(body) == 0 || !json.Valid(body) {
			return
		}
		if contentType != "" && !bytes.Contains([]byte(contentType), []byte("application/json")) {
			return
		}
		payload, err := json.Marshal(cachedResponse{Status: status, Body: string(body)})
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		defer cancel()
		_ = client.Set(ctx, key, payload, ttl).Err()
	}
}

// cacheWriter intercepta las escrituras del handler para capturar el cuerpo
// de la respuesta sin dejar de escribir al cliente real.
type cacheWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

func (w *cacheWriter) Write(b []byte) (int, error) {
	w.body.Write(b)
	return w.ResponseWriter.Write(b)
}

func (w *cacheWriter) WriteString(s string) (int, error) {
	w.body.WriteString(s)
	return w.ResponseWriter.WriteString(s)
}

func hashKey(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// SetCache guarda un valor JSON en Redis con timeout corto para no bloquear la
// peticion si Redis esta lento.
func SetCache(client *redis.Client, key string, data any, ttl time.Duration) error {
	if client == nil {
		return nil
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return client.Set(ctx, key, payload, ttl).Err()
}

// CanonicalRequestURI devuelve path + query con parametros y valores ordenados:
// la misma busqueda con filtros en otro orden usa la misma clave de cache.
// Los parametros de lista separados por coma (criteria, category) tambien se
// ordenan. La clave incluye TODOS los filtros.
func CanonicalRequestURI(u *url.URL) string {
	q := u.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(u.Path)
	first := true
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		if k == "criteria" || k == "category" {
			var parts []string
			for _, v := range vals {
				parts = append(parts, strings.Split(v, ",")...)
			}
			sort.Strings(parts)
			vals = []string{strings.Join(parts, ",")}
		} else {
			sort.Strings(vals)
		}
		for _, v := range vals {
			if first {
				b.WriteByte('?')
				first = false
			} else {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(k))
			b.WriteByte('=')
			b.WriteString(url.QueryEscape(v))
		}
	}
	return b.String()
}
