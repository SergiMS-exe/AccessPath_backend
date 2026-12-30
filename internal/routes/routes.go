package routes

import (
	"log/slog"
	"time"

	"accesspath/internal/config"
	"accesspath/internal/handlers"
	"accesspath/internal/middleware"
	"accesspath/pkg/limits"
	"accesspath/pkg/ratelimit"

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
	Account       *handlers.AccountHandler
	Sitemap       *handlers.SitemapHandler
	IsModerator   middleware.ModeratorCheck
	Fit           *handlers.FitHandler
	EmailResolver middleware.EmailResolver
	// SessionValidator comprueba que la sesion del access token siga activa.
	SessionValidator middleware.SessionValidator
	// AuthStore es el contador de limites de autenticacion (Redis con
	// respaldo en memoria).
	AuthStore ratelimit.Store
}

func Setup(h *Handlers, cache *redis.Client, cfg *config.Config) *gin.Engine {
	if cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	// Solo se confia en X-Forwarded-For si la conexion viene de un proxy de
	// TRUSTED_PROXIES; c.ClientIP() alimenta el rate limit por IP.
	if err := middleware.ConfigureProxies(r, cfg.TrustedProxies); err != nil {
		slog.Error("trusted_proxies_invalid", slog.Any("err", err))
	}

	r.Use(gin.Recovery())
	r.Use(middleware.RequestID())
	r.Use(middleware.Logger())
	r.Use(middleware.CORS(cfg.CORSAllowedOrigins))
	r.Use(middleware.SecurityHeaders(cfg))

	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	if cfg.SwaggerEnabled {
		r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}

	auth := middleware.AuthWithSessions(cfg.JWTSecret, h.EmailResolver, h.SessionValidator)
	optAuth := middleware.OptionalAuth(cfg.JWTSecret, h.EmailResolver, h.SessionValidator)

	// Limites de rate limit. Si Redis es nil (cache == nil) el middleware hace
	// fail-open y deja pasar. OWASP API4 + API6.
	// Autenticacion: Redis con respaldo en memoria (nunca fail-open).
	as := h.AuthStore
	if as == nil {
		as = ratelimit.NewFallbackStore(ratelimit.NewRedisStore(cache))
	}
	rlLogin := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitLoginPerMinute, time.Minute)
	rlRegister := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitRegisterPerHour, time.Hour)
	rlSignup := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitSignupPerHour, time.Hour)
	rlRefresh := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitRefreshPerMinute, time.Minute)
	rlLogout := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitLogoutPerMinute, time.Minute)
	rlForgot := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitForgotPerHour, time.Hour)
	rlReset := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitResetPerHour, time.Hour)
	rlVerify := middleware.RateLimitStrict(as, middleware.KeyByIP, limits.RateLimitVerifyPerHour, time.Hour)
	rlChangePwd := middleware.RateLimitStrict(as, middleware.KeyByUserID, limits.RateLimitChangePasswordPerHour, time.Hour)
	rlResend := middleware.RateLimitStrict(as, middleware.KeyByUserID, limits.RateLimitResendVerifyPerHour, time.Hour)
	// Contenido: por usuario (con respaldo en memoria si Redis cae).
	rlContribution := middleware.RateLimitStrict(as, middleware.KeyByUserID, limits.RateLimitContributionPerMinute, time.Minute)
	rlSubmission := middleware.RateLimitStrict(as, middleware.KeyByUserID, limits.RateLimitSubmissionPerHour, time.Hour)
	rlPlaceCreate := middleware.RateLimitStrict(as, middleware.KeyByUserID, limits.RateLimitPlaceCreatePerDay, 24*time.Hour)
	rlReport := middleware.RateLimitStrict(as, middleware.KeyByUserID, limits.RateLimitReportPerHour, time.Hour)
	rlFromCatalog := middleware.RateLimitStrict(as, middleware.KeyByUserID, limits.RateLimitFromCatalogPerHour, time.Hour)
	rlSearch := middleware.RateLimit(cache, middleware.KeyByIP, limits.RateLimitSearchPerSecond, time.Second)
	// Fallback comunitario: resolver enlaces y crear sitios son operaciones
	// caras y abusables. Plan: 10 enlaces/hora y 5 altas/dia por usuario.
	rlResolveLink := middleware.RateLimit(cache, middleware.KeyByUserID, limits.RateLimitResolveLinkPerHour, time.Hour)
	rlCommunity := middleware.RateLimit(cache, middleware.KeyByUserID, limits.RateLimitCommunityPerDay, 24*time.Hour)

	// Por debajo del WriteTimeout del servidor, para poder contestar un 503.
	readTimeout := middleware.RequestTimeout(9 * time.Second)
	searchSlots := middleware.ConcurrencyLimit(cfg.SearchMaxConcurrent, time.Second)
	searchTimeout := middleware.RequestTimeout(cfg.SearchTimeout)
	uploadDeadlines := middleware.ExtendDeadlines(limits.UploadTimeout)

	v1 := r.Group("/api/v1")
	{
		// Auth - publica, con rate limit por IP.
		authGroup := v1.Group("/auth")
		{
			if cfg.LegacyRegisterEnabled {
				authGroup.POST("/register", rlRegister, h.User.Register)
			}
			authGroup.POST("/signup", rlSignup, h.User.Signup)
			authGroup.POST("/login", rlLogin, h.User.Login)
			authGroup.POST("/refresh", rlRefresh, h.User.Refresh)
			authGroup.POST("/logout", rlLogout, h.User.Logout)
			authGroup.POST("/logout-all", rlLogout, auth, h.User.LogoutAll)
			authGroup.POST("/forgot-password", rlForgot, h.User.ForgotPassword)
			authGroup.POST("/reset-password", rlReset, h.User.ResetPassword)
			authGroup.POST("/verify-email", rlVerify, h.User.VerifyEmail)
		}

		// Users
		users := v1.Group("/users")
		{
			// Perfil publico (sin PII: no expone email).
			users.GET("/:id", auth, h.User.GetProfile)
			// Las colecciones solo son visibles para su propietario autenticado.
			users.GET("/:id/collections", auth, h.Collection.GetByUser)
		}

		// Catalogo del formulario (reemplaza /categories)
		v1.GET("/dimensions", h.Catalog.GetDimensions)

		// Places
		places := v1.Group("/places", readTimeout)
		{
			places.GET("", middleware.Cache(cache, "places"), h.Place.GetAll)
			places.GET("/sitemap", h.Sitemap.List)
			places.GET("/map", h.Place.GetByBounds)
			places.GET("/nearby", middleware.Cache(cache, "nearby"), h.Place.GetNearby)
			places.GET("/search", rlSearch, middleware.CacheSearch(cache), searchSlots, searchTimeout, h.Place.Search)
			places.GET("/filter-suggestions", h.Place.SuggestFilters)
			places.POST("/from-catalog", auth, rlFromCatalog, h.Place.ImportFromCatalog)
			places.POST("/resolve-link", auth, rlResolveLink, h.Place.ResolveLink)
			places.POST("/community", auth, rlCommunity, h.Place.CreateCommunity)
			places.GET("/:id", optAuth, h.Place.GetByID)
			places.POST("", auth, rlPlaceCreate, h.Place.Create)
			places.PUT("/:id", auth, h.Place.Update)
			places.DELETE("/:id", auth, h.Place.Delete)

			places.GET("/:id/submissions", optAuth, h.Submission.GetByPlace)
			places.GET("/:id/next-question", auth, h.Contribution.NextQuestion)
		}

		// Denuncias (cualquier usuario autenticado)
		v1.POST("/reports", auth, rlReport, h.Account.CreateReport)

		// Moderacion: rol comprobado en servidor.
		mod := v1.Group("/moderation")
		mod.Use(auth, middleware.RequireModerator(h.IsModerator))
		{
			mod.GET("/reports", h.Account.ListReports)
			mod.POST("/reports/:id/resolve", h.Account.ResolveReport)
			mod.GET("/places", h.Account.PendingPlaces)
			mod.POST("/places/:id/decision", h.Account.DecidePlace)
			mod.GET("/log", h.Account.ModerationLog)
		}

		// Contributions (contribucion atomica; user_id del token)
		contributions := v1.Group("/contributions")
		contributions.Use(auth)
		{
			contributions.POST("", rlContribution, h.Contribution.Create)
			contributions.DELETE("/:id", h.Contribution.Delete)
		}

		// Submissions (valoracion viva del usuario: comentario + fotos)
		submissions := v1.Group("/submissions")
		submissions.Use(auth)
		{
			submissions.PUT("", rlSubmission, uploadDeadlines, h.Submission.Save)
		}

		// Perfil funcional del usuario (opt-in)
		me := v1.Group("/me")
		// Todo /me es personal: nunca en caches compartidas ni del navegador.
		me.Use(auth, middleware.NoStore())
		{
			me.GET("", h.User.Me)
			me.GET("/export", h.Account.Export)
			me.DELETE("/account", rlChangePwd, h.Account.DeleteAccount)
			me.PUT("/alias", h.Account.SetAlias)
			me.GET("/blocks", h.Account.ListBlocks)
			me.POST("/blocks", h.Account.Block)
			me.DELETE("/blocks/:userId", h.Account.Unblock)
			me.POST("/password", rlChangePwd, h.User.ChangePassword)
			me.POST("/verify-email/resend", rlResend, h.User.ResendVerification)
			me.GET("/profile", h.Profile.Get)
			me.PUT("/profile", h.Profile.Set)
			me.DELETE("/profile", h.Profile.Delete)

			// "Apto para mi": las necesidades las lee el servidor del perfil.
			me.GET("/places/:id/fit", h.Fit.ForPlace)
			me.GET("/fit", h.Fit.ForPlaces)
			me.GET("/profile/priorities", h.Fit.Priorities)
			me.PUT("/profile/priorities", h.Fit.SetPriority)
			me.DELETE("/profile/priorities", h.Fit.ResetPriorities)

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
