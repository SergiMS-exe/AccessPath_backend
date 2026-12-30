package fakes

import (
	"context"
	"errors"

	"accesspath/internal/models"
)

// PhotoSvc es un stub de services.PhotoServiceInterface.
type PhotoSvc struct {
	UploadFn func(ctx context.Context, data []byte) (url, objectKey string, err error)
}

func (f *PhotoSvc) Upload(ctx context.Context, data []byte) (string, string, error) {
	if f.UploadFn != nil {
		return f.UploadFn(ctx, data)
	}
	return "", "", errors.New("PhotoSvc.Upload not stubbed")
}

// SvcUser es un stub de services.UserService.
type SvcUser struct {
	GetByIDFn    func(ctx context.Context, id int64) (*models.User, error)
	GetByEmailFn func(ctx context.Context, email string) (*models.User, error)
	RegisterFn   func(ctx context.Context, req models.CreateUserRequest) (*models.User, error)
	LoginFn      func(ctx context.Context, req models.LoginRequest) (*models.User, error)
}

func (f *SvcUser) GetByID(ctx context.Context, id int64) (*models.User, error) {
	if f.GetByIDFn != nil {
		return f.GetByIDFn(ctx, id)
	}
	return nil, errors.New("SvcUser.GetByID not stubbed")
}

func (f *SvcUser) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	if f.GetByEmailFn != nil {
		return f.GetByEmailFn(ctx, email)
	}
	return nil, errors.New("SvcUser.GetByEmail not stubbed")
}

func (f *SvcUser) Register(ctx context.Context, req models.CreateUserRequest) (*models.User, error) {
	if f.RegisterFn != nil {
		return f.RegisterFn(ctx, req)
	}
	return nil, errors.New("SvcUser.Register not stubbed")
}

func (f *SvcUser) Login(ctx context.Context, req models.LoginRequest) (*models.User, error) {
	if f.LoginFn != nil {
		return f.LoginFn(ctx, req)
	}
	return nil, errors.New("SvcUser.Login not stubbed")
}

// SvcPlace es un stub de services.PlaceService.
type SvcPlace struct {
	GetAllFn            func(ctx context.Context, filters models.PlaceFilters) (*models.PlaceListResult, error)
	GetByBoundsFn       func(ctx context.Context, filters models.BoundsFilter) ([]models.PlaceMapItem, error)
	GetNearbyFn         func(ctx context.Context, filters models.NearbyFilter) ([]models.PlaceWithDistance, error)
	GetByIDFn           func(ctx context.Context, id, viewerID int64) (*models.PlaceDetail, error)
	SubmissionsLimit    int // ultimo valor recibido por GetByID
	CreateFn            func(ctx context.Context, req models.CreatePlaceRequest) (*models.Place, error)
	UpdateFn            func(ctx context.Context, id, userID int64, req models.UpdatePlaceRequest) (*models.Place, error)
	DeleteFn            func(ctx context.Context, id, userID int64) error
	SearchFn            func(ctx context.Context, opts models.SearchOptions) ([]models.PlaceSearchItem, error)
	SuggestFiltersFn    func(ctx context.Context, criteria *models.CriteriaFilter) ([]models.FilterSuggestion, error)
	ImportFromCatalogFn func(ctx context.Context, source, externalID string, placeID, userID int64) (*models.Place, error)
	ResolveLinkFn       func(ctx context.Context, rawURL string) (*models.ResolvedLink, error)
	CreateCommunityFn   func(ctx context.Context, req models.CreateCommunityPlaceRequest, userID int64) (*models.Place, bool, error)
}

func (f *SvcPlace) GetAll(ctx context.Context, filters models.PlaceFilters) (*models.PlaceListResult, error) {
	if f.GetAllFn != nil {
		return f.GetAllFn(ctx, filters)
	}
	return nil, errors.New("SvcPlace.GetAll not stubbed")
}

func (f *SvcPlace) GetByBounds(ctx context.Context, filters models.BoundsFilter) ([]models.PlaceMapItem, error) {
	if f.GetByBoundsFn != nil {
		return f.GetByBoundsFn(ctx, filters)
	}
	return nil, errors.New("SvcPlace.GetByBounds not stubbed")
}

func (f *SvcPlace) GetNearby(ctx context.Context, filters models.NearbyFilter) ([]models.PlaceWithDistance, error) {
	if f.GetNearbyFn != nil {
		return f.GetNearbyFn(ctx, filters)
	}
	return nil, errors.New("SvcPlace.GetNearby not stubbed")
}

func (f *SvcPlace) GetByID(ctx context.Context, id, viewerID int64, submissionsLimit int) (*models.PlaceDetail, error) {
	if f.GetByIDFn != nil {
		f.SubmissionsLimit = submissionsLimit
		return f.GetByIDFn(ctx, id, viewerID)
	}
	return nil, errors.New("SvcPlace.GetByID not stubbed")
}

func (f *SvcPlace) Create(ctx context.Context, req models.CreatePlaceRequest) (*models.Place, error) {
	if f.CreateFn != nil {
		return f.CreateFn(ctx, req)
	}
	return nil, errors.New("SvcPlace.Create not stubbed")
}

func (f *SvcPlace) Update(ctx context.Context, id, userID int64, req models.UpdatePlaceRequest) (*models.Place, error) {
	if f.UpdateFn != nil {
		return f.UpdateFn(ctx, id, userID, req)
	}
	return nil, errors.New("SvcPlace.Update not stubbed")
}

func (f *SvcPlace) Delete(ctx context.Context, id, userID int64) error {
	if f.DeleteFn != nil {
		return f.DeleteFn(ctx, id, userID)
	}
	return errors.New("SvcPlace.Delete not stubbed")
}

func (f *SvcPlace) Search(ctx context.Context, opts models.SearchOptions) ([]models.PlaceSearchItem, error) {
	if f.SearchFn != nil {
		return f.SearchFn(ctx, opts)
	}
	return nil, errors.New("SvcPlace.Search not stubbed")
}

func (f *SvcPlace) SuggestFilters(ctx context.Context, criteria *models.CriteriaFilter) ([]models.FilterSuggestion, error) {
	if f.SuggestFiltersFn != nil {
		return f.SuggestFiltersFn(ctx, criteria)
	}
	return nil, errors.New("SvcPlace.SuggestFilters not stubbed")
}

func (f *SvcPlace) ImportFromCatalog(ctx context.Context, source, externalID string, placeID, userID int64) (*models.Place, error) {
	if f.ImportFromCatalogFn != nil {
		return f.ImportFromCatalogFn(ctx, source, externalID, placeID, userID)
	}
	return nil, errors.New("SvcPlace.ImportFromCatalog not stubbed")
}

func (f *SvcPlace) ResolveLink(ctx context.Context, rawURL string) (*models.ResolvedLink, error) {
	if f.ResolveLinkFn != nil {
		return f.ResolveLinkFn(ctx, rawURL)
	}
	return nil, errors.New("SvcPlace.ResolveLink not stubbed")
}

func (f *SvcPlace) CreateCommunity(ctx context.Context, req models.CreateCommunityPlaceRequest, userID int64) (*models.Place, bool, error) {
	if f.CreateCommunityFn != nil {
		return f.CreateCommunityFn(ctx, req, userID)
	}
	return nil, false, errors.New("SvcPlace.CreateCommunity not stubbed")
}

// SvcSubmission es un stub de services.SubmissionService.
type SvcSubmission struct {
	SaveFn       func(ctx context.Context, userID int64, req models.SubmissionRequest) (*models.MySubmission, error)
	GetByPlaceFn func(ctx context.Context, placeID, viewerID int64) ([]models.SubmissionWithDetails, error)
	Page         models.SubmissionPage // ultima pagina pedida a GetPage
	Total        int
	GetMineFn    func(ctx context.Context, userID, placeID int64) (*models.MySubmission, error)
}

func (f *SvcSubmission) GetMine(ctx context.Context, userID, placeID int64) (*models.MySubmission, error) {
	if f.GetMineFn != nil {
		return f.GetMineFn(ctx, userID, placeID)
	}
	return nil, nil
}

func (f *SvcSubmission) Save(ctx context.Context, userID int64, req models.SubmissionRequest) (*models.MySubmission, error) {
	if f.SaveFn != nil {
		return f.SaveFn(ctx, userID, req)
	}
	return nil, errors.New("SvcSubmission.Save not stubbed")
}

func (f *SvcSubmission) GetByPlace(ctx context.Context, placeID, viewerID int64) ([]models.SubmissionWithDetails, error) {
	if f.GetByPlaceFn != nil {
		return f.GetByPlaceFn(ctx, placeID, viewerID)
	}
	return nil, errors.New("SvcSubmission.GetByPlace not stubbed")
}

// GetPage reutiliza GetByPlaceFn y guarda la pagina pedida.
func (f *SvcSubmission) GetPage(ctx context.Context, placeID, viewerID int64, page models.SubmissionPage) ([]models.SubmissionWithDetails, error) {
	f.Page = page
	return f.GetByPlace(ctx, placeID, viewerID)
}

func (f *SvcSubmission) CountByPlace(context.Context, int64, int64) (int, error) {
	return f.Total, nil
}

// SvcProfile es un stub de services.ProfileService.
type SvcProfile struct {
	GetFn    func(ctx context.Context, userID int64) (*models.ProfileResponse, error)
	SetFn    func(ctx context.Context, userID int64, req models.ProfileRequest) (*models.ProfileResponse, error)
	DeleteFn func(ctx context.Context, userID int64) error
}

func (f *SvcProfile) Get(ctx context.Context, userID int64) (*models.ProfileResponse, error) {
	if f.GetFn != nil {
		return f.GetFn(ctx, userID)
	}
	return nil, errors.New("SvcProfile.Get not stubbed")
}

func (f *SvcProfile) Set(ctx context.Context, userID int64, req models.ProfileRequest) (*models.ProfileResponse, error) {
	if f.SetFn != nil {
		return f.SetFn(ctx, userID, req)
	}
	return nil, errors.New("SvcProfile.Set not stubbed")
}

func (f *SvcProfile) Delete(ctx context.Context, userID int64) error {
	if f.DeleteFn != nil {
		return f.DeleteFn(ctx, userID)
	}
	return errors.New("SvcProfile.Delete not stubbed")
}

// SvcCollection es un stub de services.CollectionService.
type SvcCollection struct {
	GetByUserFn   func(ctx context.Context, userID int64) ([]models.Collection, error)
	GetByIDFn     func(ctx context.Context, id int64) (*models.Collection, error)
	CreateFn      func(ctx context.Context, req models.CreateCollectionRequest) (*models.Collection, error)
	DeleteFn      func(ctx context.Context, id, userID int64) error
	AddPlaceFn    func(ctx context.Context, collectionID, placeID, userID int64) error
	RemovePlaceFn func(ctx context.Context, collectionID, placeID, userID int64) error
	GetPlacesFn   func(ctx context.Context, collectionID, userID int64) ([]models.PlaceMapItem, error)
}

func (f *SvcCollection) GetByUser(ctx context.Context, userID int64) ([]models.Collection, error) {
	if f.GetByUserFn != nil {
		return f.GetByUserFn(ctx, userID)
	}
	return nil, errors.New("SvcCollection.GetByUser not stubbed")
}

func (f *SvcCollection) GetByID(ctx context.Context, id int64) (*models.Collection, error) {
	if f.GetByIDFn != nil {
		return f.GetByIDFn(ctx, id)
	}
	return nil, errors.New("SvcCollection.GetByID not stubbed")
}

func (f *SvcCollection) Create(ctx context.Context, req models.CreateCollectionRequest) (*models.Collection, error) {
	if f.CreateFn != nil {
		return f.CreateFn(ctx, req)
	}
	return nil, errors.New("SvcCollection.Create not stubbed")
}

func (f *SvcCollection) Delete(ctx context.Context, id, userID int64) error {
	if f.DeleteFn != nil {
		return f.DeleteFn(ctx, id, userID)
	}
	return errors.New("SvcCollection.Delete not stubbed")
}

func (f *SvcCollection) AddPlace(ctx context.Context, collectionID, placeID, userID int64) error {
	if f.AddPlaceFn != nil {
		return f.AddPlaceFn(ctx, collectionID, placeID, userID)
	}
	return errors.New("SvcCollection.AddPlace not stubbed")
}

func (f *SvcCollection) RemovePlace(ctx context.Context, collectionID, placeID, userID int64) error {
	if f.RemovePlaceFn != nil {
		return f.RemovePlaceFn(ctx, collectionID, placeID, userID)
	}
	return errors.New("SvcCollection.RemovePlace not stubbed")
}

func (f *SvcCollection) GetPlaces(ctx context.Context, collectionID, userID int64) ([]models.PlaceMapItem, error) {
	if f.GetPlacesFn != nil {
		return f.GetPlacesFn(ctx, collectionID, userID)
	}
	return nil, errors.New("SvcCollection.GetPlaces not stubbed")
}

// SvcSavedPlace es un stub de services.SavedPlaceService.
type SvcSavedPlace struct {
	ListFn   func(ctx context.Context, userID int64) ([]models.PlaceMapItem, error)
	SaveFn   func(ctx context.Context, userID, placeID int64) error
	RemoveFn func(ctx context.Context, userID, placeID int64) error
}

func (f *SvcSavedPlace) List(ctx context.Context, userID int64) ([]models.PlaceMapItem, error) {
	if f.ListFn != nil {
		return f.ListFn(ctx, userID)
	}
	return nil, errors.New("SvcSavedPlace.List not stubbed")
}

func (f *SvcSavedPlace) Save(ctx context.Context, userID, placeID int64) error {
	if f.SaveFn != nil {
		return f.SaveFn(ctx, userID, placeID)
	}
	return errors.New("SvcSavedPlace.Save not stubbed")
}

func (f *SvcSavedPlace) Remove(ctx context.Context, userID, placeID int64) error {
	if f.RemoveFn != nil {
		return f.RemoveFn(ctx, userID, placeID)
	}
	return errors.New("SvcSavedPlace.Remove not stubbed")
}

// SvcCatalog es un stub de services.CatalogService.
type SvcCatalog struct {
	GetCatalogFn func(ctx context.Context) ([]models.DimensionDetail, error)
}

func (f *SvcCatalog) GetCatalog(ctx context.Context) ([]models.DimensionDetail, error) {
	if f.GetCatalogFn != nil {
		return f.GetCatalogFn(ctx)
	}
	return nil, errors.New("SvcCatalog.GetCatalog not stubbed")
}

// SvcContribution es un stub de services.ContributionService.
type SvcContribution struct {
	CreateFn func(ctx context.Context, userID int64, req models.ContributionRequest) (*models.ContributionResult, error)
	DeleteFn func(ctx context.Context, userID, id int64) (*models.ContributionResult, error)
}

func (f *SvcContribution) Create(ctx context.Context, userID int64, req models.ContributionRequest) (*models.ContributionResult, error) {
	if f.CreateFn != nil {
		return f.CreateFn(ctx, userID, req)
	}
	return nil, errors.New("SvcContribution.Create not stubbed")
}

func (f *SvcContribution) Delete(ctx context.Context, userID, id int64) (*models.ContributionResult, error) {
	if f.DeleteFn != nil {
		return f.DeleteFn(ctx, userID, id)
	}
	return nil, errors.New("SvcContribution.Delete not stubbed")
}

// SvcQuestion es un stub de services.QuestionService.
type SvcQuestion struct {
	NextFn func(ctx context.Context, userID, placeID int64) (*models.NextQuestionResponse, error)
}

func (f *SvcQuestion) Next(ctx context.Context, userID, placeID int64) (*models.NextQuestionResponse, error) {
	if f.NextFn != nil {
		return f.NextFn(ctx, userID, placeID)
	}
	return nil, errors.New("SvcQuestion.Next not stubbed")
}

// SvcAuth es un stub de services.AuthService.
type SvcAuth struct {
	LoginFn          func(ctx context.Context, req models.LoginRequest, ip string) (*models.LoginResponse, error)
	LegacyRegisterFn func(ctx context.Context, req models.CreateUserRequest) (*models.LoginResponse, error)
	SignupFn         func(ctx context.Context, req models.SignupRequest) error
	RefreshFn        func(ctx context.Context, raw string) (*models.TokenPair, error)
	LogoutFn         func(ctx context.Context, raw string) error
	LogoutAllFn      func(ctx context.Context, userID int64) error
	ChangePasswordFn func(ctx context.Context, userID int64, req models.ChangePasswordRequest) (*models.TokenPair, error)
	ForgotFn         func(ctx context.Context, email string) error
	ResetFn          func(ctx context.Context, tok, pw string) error
	VerifyFn         func(ctx context.Context, tok string) error
	ResendFn         func(ctx context.Context, userID int64) error
	SessionActiveFn  func(ctx context.Context, sid string) (bool, error)
}

var errAuthNotStubbed = errors.New("SvcAuth: not stubbed")

func (f *SvcAuth) Login(ctx context.Context, r models.LoginRequest, ip string) (*models.LoginResponse, error) {
	if f.LoginFn != nil {
		return f.LoginFn(ctx, r, ip)
	}
	return nil, errAuthNotStubbed
}
func (f *SvcAuth) LegacyRegister(ctx context.Context, r models.CreateUserRequest) (*models.LoginResponse, error) {
	if f.LegacyRegisterFn != nil {
		return f.LegacyRegisterFn(ctx, r)
	}
	return nil, errAuthNotStubbed
}
func (f *SvcAuth) Signup(ctx context.Context, r models.SignupRequest) error {
	if f.SignupFn != nil {
		return f.SignupFn(ctx, r)
	}
	return errAuthNotStubbed
}
func (f *SvcAuth) Refresh(ctx context.Context, raw string) (*models.TokenPair, error) {
	if f.RefreshFn != nil {
		return f.RefreshFn(ctx, raw)
	}
	return nil, errAuthNotStubbed
}
func (f *SvcAuth) Logout(ctx context.Context, raw string) error {
	if f.LogoutFn != nil {
		return f.LogoutFn(ctx, raw)
	}
	return errAuthNotStubbed
}
func (f *SvcAuth) LogoutAll(ctx context.Context, id int64) error {
	if f.LogoutAllFn != nil {
		return f.LogoutAllFn(ctx, id)
	}
	return errAuthNotStubbed
}
func (f *SvcAuth) ChangePassword(ctx context.Context, id int64, r models.ChangePasswordRequest) (*models.TokenPair, error) {
	if f.ChangePasswordFn != nil {
		return f.ChangePasswordFn(ctx, id, r)
	}
	return nil, errAuthNotStubbed
}
func (f *SvcAuth) ForgotPassword(ctx context.Context, email string) error {
	if f.ForgotFn != nil {
		return f.ForgotFn(ctx, email)
	}
	return errAuthNotStubbed
}
func (f *SvcAuth) ResetPassword(ctx context.Context, tok, pw string) error {
	if f.ResetFn != nil {
		return f.ResetFn(ctx, tok, pw)
	}
	return errAuthNotStubbed
}
func (f *SvcAuth) VerifyEmail(ctx context.Context, tok string) error {
	if f.VerifyFn != nil {
		return f.VerifyFn(ctx, tok)
	}
	return errAuthNotStubbed
}
func (f *SvcAuth) ResendVerification(ctx context.Context, id int64) error {
	if f.ResendFn != nil {
		return f.ResendFn(ctx, id)
	}
	return errAuthNotStubbed
}
func (f *SvcAuth) SessionActive(ctx context.Context, sid string) (bool, error) {
	if f.SessionActiveFn != nil {
		return f.SessionActiveFn(ctx, sid)
	}
	return false, errAuthNotStubbed
}

// Metodos nuevos de SvcUser.
func (f *SvcUser) CreateAccount(context.Context, models.SignupRequest) (*models.User, bool, error) {
	return nil, false, errors.New("SvcUser.CreateAccount not stubbed")
}
func (f *SvcUser) ChangePassword(context.Context, int64, string, string) error {
	return errors.New("SvcUser.ChangePassword not stubbed")
}
func (f *SvcUser) SetPassword(context.Context, int64, string) error {
	return errors.New("SvcUser.SetPassword not stubbed")
}
func (f *SvcUser) MarkEmailVerified(context.Context, int64) error {
	return errors.New("SvcUser.MarkEmailVerified not stubbed")
}
