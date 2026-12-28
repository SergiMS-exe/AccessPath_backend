package middleware

import (
	"accesspath/internal/config"

	"github.com/gin-gonic/gin"
)

// ConfigureProxies fija los proxies de confianza del motor. Solo las
// peticiones cuyo origen directo este en la lista pueden fijar la IP real con
// X-Forwarded-For; para el resto se usa la IP de la conexion. Una lista vacia
// no confia en ninguno y nunca se acepta un rango que cubra todo Internet.
func ConfigureProxies(r *gin.Engine, proxies []string) error {
	list, err := config.ValidateTrustedProxies(proxies)
	if err != nil {
		_ = r.SetTrustedProxies(nil)
		return err
	}
	if len(list) == 0 {
		return r.SetTrustedProxies(nil)
	}
	return r.SetTrustedProxies(list)
}
