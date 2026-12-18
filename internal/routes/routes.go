package routes

import (
	"time"

	"accesspath/internal/config"
	"accesspath/internal/handlers"
	"accesspath/internal/middleware"
	"accesspath/pkg/limits"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

type Handlers struct {
	Place         *handlers.PlaceHandler
	Catalog       *handlers.CatalogHandler
	Contribution  *handlers.ContributionHandler
	Submission    *handlers.SubmissionHandler
	Profile       *handlers.ProfileHandler
	Collection    *handlers.CollectionHandler
	SavedPlace    *handlers.SavedPlaceHandler
	User          *handlers.UserHandler
	EmailResolver middleware.EmailResolver
}

func Setup(h *Handlers, cache *redis.Client, cfg *config.Config) *gin.Engine {
	if cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	// No confiar en cabeceras X-Forwarded-For/X-Real-IP no verificadas: el rate
	// limit por IP usa c.ClientIP() y debe ser la IP real de la conexion.
	_ = r.SetTrustedProxies(nil)

	r.Use(gin.Recovery())
	r.Use(middleware.RequestID())
	r.Use(middleware.Logger())
	r.Use(middleware.CORS())
	r.Use(middleware.SecurityHeaders(cfg))

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	auth := middleware.Auth(cfg.JWTSecret, h.EmailResolver)

	// Limites de rate limit. Si Redis es nil (cache == nil) el middleware hace
	// fail-open y deja pasar. OWASP API4 + API6.
	rlLogin := middleware.RateLimit(cache, middleware.KeyByIP, limits.RateLimitLoginPerMinute, time.Minute)
	rlRegister := middleware.RateLimit(cache, middleware.KeyByIP, limits.RateLimitRegisterPerHour, time.Hour)
	rlRefresh := middleware.RateLimit(cache, middleware.KeyByIP, limits.RateLimitRefreshPerMinute, time.Minute)
	rlSearch := middleware.RateLimit(cache, middleware.KeyByIP, limits.RateLimitSearchPerSecond, time.Second)
	// Fallback comunitario: resolver enlaces y crear sitios son operaciones
	// caras y abusables. Plan: 10 enlaces/hora y 5 altas/dia por usuario.
	rlResolveLink := middleware.RateLimit(cache, middleware.KeyByUserID, limits.RateLimitResolveLinkPerHour, time.Hour)
	rlCommunity := middleware.RateLimit(cache, middleware.KeyByUserID, limits.RateLimitCommunityPerDay, 24*time.Hour)

	v1 := r.Group("/api/v1")
	{
		// Auth - publica, con rate limit por IP.
		authGroup := v1.Group("/auth")
		{
			authGroup.POST("/register", rlRegister, h.User.Register)
			authGroup.POST("/login", rlLogin, h.User.Login)
			authGroup.POST("/refresh", rlRefresh, h.User.Refresh)
		}

		// Users
		users := v1.Group("/users")
		{
			// Perfil publico (sin PII: no expone email).
			users.GET("/:id", h.User.GetProfile)
			// Las colecciones solo son visibles para su propietario autenticado.
			users.GET("/:id/collections", auth, h.Collection.GetByUser)
		}

		// Catalogo del formulario (reemplaza /categories)
		v1.GET("/dimensions", h.Catalog.GetDimensions)

		// Places
		places := v1.Group("/places")
		{
			places.GET("", middleware.Cache(cache, "places"), h.Place.GetAll)
			places.GET("/map", h.Place.GetByBounds)
			places.GET("/nearby", middleware.Cache(cache, "nearby"), h.Place.GetNearby)
			places.GET("/search", rlSearch, h.Place.Search)
			places.POST("/from-catalog", auth, h.Place.ImportFromCatalog)
			places.POST("/resolve-link", auth, rlResolveLink, h.Place.ResolveLink)
			places.POST("/community", auth, rlCommunity, h.Place.CreateCommunity)
			places.GET("/:id", h.Place.GetByID)
			places.POST("", auth, h.Place.Create)
			places.PUT("/:id", auth, h.Place.Update)
			places.DELETE("/:id", auth, h.Place.Delete)

			places.GET("/:id/submissions", h.Submission.GetByPlace)
			places.GET("/:id/next-question", auth, h.Contribution.NextQuestion)
		}

		// Contributions (contribucion atomica; user_id del token)
		contributions := v1.Group("/contributions")
		contributions.Use(auth)
		{
			contributions.POST("", h.Contribution.Create)
			contributions.DELETE("/:id", h.Contribution.Delete)
		}

		// Submissions (valoracion viva del usuario: comentario + fotos)
		submissions := v1.Group("/submissions")
		submissions.Use(auth)
		{
			submissions.PUT("", h.Submission.Save)
		}

		// Perfil funcional del usuario (opt-in)
		me := v1.Group("/me")
		me.Use(auth)
		{
			me.GET("/profile", h.Profile.Get)
			me.PUT("/profile", h.Profile.Set)
			me.DELETE("/profile", h.Profile.Delete)

			// Sitios guardados (favoritos) del usuario.
			me.GET("/saved-places", h.SavedPlace.List)
			me.PUT("/saved-places/:placeId", h.SavedPlace.Save)
			me.DELETE("/saved-places/:placeId", h.SavedPlace.Remove)
		}

		// Collections
		collections := v1.Group("/collections")
		collections.Use(auth)
		{
			collections.POST("", h.Collection.Create)
			collections.DELETE("/:id", h.Collection.Delete)
			collections.GET("/:id/places", h.Collection.GetPlaces)
			collections.POST("/:id/places/:placeId", h.Collection.AddPlace)
			collections.DELETE("/:id/places/:placeId", h.Collection.RemovePlace)
		}
	}

	return r
}
