package app

import (
	"context"
	"strings"

	"accesspath/internal/config"
	"accesspath/internal/handlers"
	"accesspath/internal/middleware"
	"accesspath/internal/repositories"
	"accesspath/internal/routes"
	"accesspath/internal/services"
	"accesspath/pkg/catalog"
	"accesspath/pkg/gmaplink"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
)

func BuildHandlers(db *pgxpool.Pool, minioClient *minio.Client, cfg *config.Config) *routes.Handlers {
	repos := repositories.New(db)

	accSvc := services.NewAccessibilityService(cfg.Accessibility)
	photoSvc := services.NewPhotoService(minioClient, cfg.MinioBucket, cfg.MinioPublicBaseURL)
	submissionSvc := services.NewSubmissionService(db, repos.Submission, repos.Photo, photoSvc)

	// Catalogo local (Overture Maps): unica fuente de busqueda.
	catalogProvider := catalog.NewPostgresProvider(db, catalog.SourceOverture)
	linkResolver := gmaplink.NewResolver(cfg.PlacesLinkTimeout, cfg.PlacesLinkMaxRedirects)

	placeSvc := services.NewPlaceService(repos.Place, accSvc, submissionSvc,
		catalogProvider, linkResolver)
	catalogSvc := services.NewCatalogService(repos.Catalog)
	contribSvc := services.NewContributionService(db, repos.Contribution, repos.Submission, repos.Catalog, repos.Place, accSvc)
	questionSvc := services.NewQuestionService(cfg.Accessibility, repos.Catalog, repos.Place, repos.Contribution, repos.Profile, accSvc)
	profileSvc := services.NewProfileService(db, repos.Profile)
	collectionSvc := services.NewCollectionService(repos.Collection)
	savedPlaceSvc := services.NewSavedPlaceService(repos.SavedPlace, repos.Place, accSvc)
	userSvc := services.NewUserService(repos.User)

	// Resuelve email -> user_id para el middleware de autenticacion (los JWT
	// solo llevan el email del usuario).
	resolveEmail := func(ctx context.Context, email string) (int64, error) {
		user, err := repos.User.FindByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
		if err != nil {
			return 0, err
		}
		return user.ID, nil
	}

	return &routes.Handlers{
		Place:         handlers.NewPlaceHandler(placeSvc),
		Catalog:       handlers.NewCatalogHandler(catalogSvc),
		Contribution:  handlers.NewContributionHandler(contribSvc, questionSvc),
		Submission:    handlers.NewSubmissionHandler(submissionSvc),
		Profile:       handlers.NewProfileHandler(profileSvc),
		Collection:    handlers.NewCollectionHandler(collectionSvc),
		SavedPlace:    handlers.NewSavedPlaceHandler(savedPlaceSvc),
		User:          handlers.NewUserHandler(userSvc, cfg.JWTSecret),
		EmailResolver: middleware.EmailResolver(resolveEmail),
	}
}
