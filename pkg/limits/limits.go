// Package limits centraliza los limites y defaults de la API para que
// handlers, servicios y repositorios usen las mismas cotas reutilizables.
package limits

import "time"

const (
	// Paginacion / listados.
	DefaultPlacesLimit = 20
	MaxPlacesLimit     = 100
	DefaultMapLimit    = 100
	MaxMapLimit        = 500
	DefaultNearbyLimit = 20
	MaxNearbyLimit     = 100
	DefaultSearchLimit = 10
	MaxSearchLimit     = 20
	MaxSearchRunes     = 200

	// "Que cuenta la gente". Las apps antiguas no paginan: reciben las mas
	// recientes hasta MaxSubmissionsLegacy.
	DefaultSubmissionsLimit = 20
	MaxSubmissionsLimit     = 50
	MaxSubmissionsLegacy    = 200

	// Radio de busqueda cercana (km).
	DefaultNearbyRadiusKm = 5.0
	MaxNearbyRadiusKm     = 100.0

	// Longitudes maximas de campos de texto.
	MaxNameRunes        = 255
	MaxAddressRunes     = 500
	MaxDescriptionRunes = 2000
	MaxCategoryRunes    = 100
	MaxSourceURLRunes   = 2048
	MaxGoogleFTIDRunes  = 128
	MaxCollectionName   = 100

	// Submissions / fotos.
	MaxSubmissionBodyBytes = 44 << 20 // 44 MiB de cuerpo JSON con fotos base64
	MaxSubmissionPhotos    = 6
	MaxCommentRunes        = 2000
	MaxPhotoBytes          = 5 << 20 // 5 MiB ya decodificada
	MaxPhotoBase64Len      = 8 << 20
	MaxPhotoDimension      = 10000
	MaxPhotoPixels         = 40_000_000
	// MaxPhotoSaves limita los guardados con fotos simultaneos: cada uno ocupa
	// un nucleo, hasta 4 bytes por pixel y una conexion a la base de datos.
	MaxPhotoSaves = 3
	// UploadTimeout es el plazo de PUT /submissions (fotos por red movil).
	UploadTimeout = 2 * time.Minute

	// Rate limits por endpoint (peticiones por ventana). Se exponen aqui para
	// que rutas y tests compartan la misma politica.
	RateLimitLoginPerMinute     = 5
	RateLimitRegisterPerHour    = 3
	RateLimitRefreshPerMinute   = 30
	RateLimitSearchPerSecond    = 10
	RateLimitResolveLinkPerHour = 10
	RateLimitCommunityPerDay    = 5

	// Auth adicional.
	RateLimitSignupPerHour         = 5
	RateLimitForgotPerHour         = 5
	RateLimitResetPerHour          = 10
	RateLimitVerifyPerHour         = 20
	RateLimitLogoutPerMinute       = 30
	RateLimitChangePasswordPerHour = 10
	RateLimitResendVerifyPerHour   = 5

	// Contenido (por usuario autenticado).
	RateLimitContributionPerMinute = 60
	RateLimitSubmissionPerHour     = 30
	RateLimitPlaceCreatePerDay     = 10
	RateLimitFromCatalogPerHour    = 30
	RateLimitReportPerHour         = 30
)

// ClampInt acota v al rango [min, max]; si v < min devuelve fallback cuando
// fallback esta dentro del rango, o min en caso contrario.
func ClampInt(v, fallback, min, max int) int {
	if v < min || v > max {
		if fallback >= min && fallback <= max {
			return fallback
		}
		if v < min {
			return min
		}
		return max
	}
	return v
}

// ClampFloat acota v al rango [min, max] con fallback si esta fuera.
func ClampFloat(v, fallback, min, max float64) float64 {
	if v < min || v > max || v != v {
		if fallback >= min && fallback <= max {
			return fallback
		}
		if v < min {
			return min
		}
		return max
	}
	return v
}
