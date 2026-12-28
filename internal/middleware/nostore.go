package middleware

import "github.com/gin-gonic/gin"

// NoStore marca la respuesta como privada y no almacenable (ni en caches
// compartidas ni en el navegador). Se usa en las rutas personalizadas.
func NoStore() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Pragma", "no-cache")
		c.Writer.Header().Add("Vary", "Authorization")
		c.Next()
	}
}
