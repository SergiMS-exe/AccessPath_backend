package services

import (
	"context"
	"errors"
	"sort"
	"time"

	"accesspath/internal/config"
	"accesspath/internal/models"
	"accesspath/internal/repositories"
	"accesspath/pkg/apperr"
)

// FitDisclaimer acompana siempre al resultado: nunca promete accesibilidad.
const FitDisclaimer = "Según lo que cuenta la comunidad. No garantiza que el sitio sea accesible para ti."

// MaxFitPlaces acota las peticiones por lotes (listas y mapa).
const MaxFitPlaces = 100

var fitLabels = map[string]string{
	models.FitEncaja:      "Encaja contigo",
	models.FitConReservas: "Encaja con salvedades",
	models.FitNoEncaja:    "No encaja",
	models.FitFaltanDatos: "Faltan datos",
}

// FitCriterion es un criterio considerado para un usuario y un lugar.
type FitCriterion struct {
	Key        string
	Prompt     string
	Level      string // imprescindible | preferible
	Applicable bool
	Row        models.CriterionAggRow
}

// ComputeFit aplica las reglas de "Apto para mi" en este orden:
//  1. algun imprescindible en rojo -> No encaja (aunque falten otros datos);
//  2. algun imprescindible sin datos -> Faltan datos;
//  3. algun imprescindible en amarillo, o un preferible en rojo/amarillo -> Con reservas;
//  4. en otro caso -> Encaja contigo.
//
// Un preferible sin datos se muestra como "sin confirmar" pero no cambia el
// resultado. Falta de datos nunca equivale a apto: si nada es imprescindible y
// no hay ningun dato relevante, el resultado es Faltan datos. Un criterio
// dependiente que no aplica no cuenta como falta de datos. Logica solo en el
// backend; funcion pura para poder probarla.
func ComputeFit(acc AccessibilityService, crits []FitCriterion) models.FitResult {
	res := models.FitResult{
		Available: true, Disclaimer: FitDisclaimer,
		Met: []models.FitItem{}, Failed: []models.FitItem{}, Reservations: []models.FitItem{},
		Unconfirmed: []models.FitItem{}, NotApplicable: []models.FitItem{},
	}
	var essentialFailed, essentialMissing, essentialYellow, prefBad bool
	essentials, withData := 0, 0
	var last *time.Time

	for _, c := range crits {
		score := acc.DeriveCriterion(c.Row)
		item := models.FitItem{CriterionKey: c.Key, Prompt: c.Prompt, ShortLabel: score.ShortLabel, Level: c.Level, State: score.State, NDefined: score.Confidence.NDefined}
		if !c.Applicable {
			res.NotApplicable = append(res.NotApplicable, item)
			continue
		}
		essential := c.Level == models.LevelEssential
		if essential {
			essentials++
		}
		switch score.State {
		case models.StateNoData:
			res.Unconfirmed = append(res.Unconfirmed, item)
			if essential {
				essentialMissing = true
			}
			continue
		case models.StateGreen:
			res.Met = append(res.Met, item)
		case models.StateRed:
			res.Failed = append(res.Failed, item)
			if essential {
				essentialFailed = true
			} else {
				prefBad = true
			}
		default: // amarillo
			res.Reservations = append(res.Reservations, item)
			if essential {
				essentialYellow = true
			} else {
				prefBad = true
			}
		}
		withData++
		if score.Confidence.NDefined > res.Confirmations {
			res.Confirmations = score.Confidence.NDefined
		}
		if t := c.Row.LastContributionAt; t != nil && (last == nil || t.After(*last)) {
			last = t
		}
	}
	res.LastDataAt = last

	switch {
	case essentialFailed:
		res.Result = models.FitNoEncaja
	case essentialMissing:
		res.Result = models.FitFaltanDatos
	case essentialYellow || prefBad:
		res.Result = models.FitConReservas
	case essentials == 0 && withData == 0:
		res.Result = models.FitFaltanDatos
	default:
		res.Result = models.FitEncaja
	}
	res.Label = fitLabels[res.Result]
	return res
}

// FitService calcula "Apto para mi" leyendo el perfil en el servidor: las
// necesidades nunca viajan en URLs, logs ni cuerpos del cliente.
type FitService interface {
	ForPlace(ctx context.Context, userID, placeID int64) (*models.FitResult, error)
	ForPlaces(ctx context.Context, userID int64, placeIDs []int64) ([]models.FitResult, error)
	Priorities(ctx context.Context, userID int64) (*models.PrioritiesResponse, error)
	SetPriority(ctx context.Context, userID int64, req models.SetPriorityRequest) error
	ResetPriorities(ctx context.Context, userID int64) error
}

type pgFitService struct {
	acc         AccessibilityService
	cfg         *config.AccessibilityThresholds
	needs       *config.NeedsConfig
	catalogRepo repositories.CatalogRepository
	placeRepo   repositories.PlaceRepository
	profileRepo repositories.ProfileRepository
	fitRepo     repositories.FitRepository
}

func NewFitService(acc AccessibilityService, cfg *config.AccessibilityThresholds, needs *config.NeedsConfig,
	catalogRepo repositories.CatalogRepository, placeRepo repositories.PlaceRepository,
	profileRepo repositories.ProfileRepository, fitRepo repositories.FitRepository) FitService {
	return &pgFitService{acc: acc, cfg: cfg, needs: needs, catalogRepo: catalogRepo,
		placeRepo: placeRepo, profileRepo: profileRepo, fitRepo: fitRepo}
}

var _ FitService = (*pgFitService)(nil)

// ErrFitConsentRequired se devuelve al editar prioridades sin consentimiento vigente.
var ErrFitConsentRequired = errors.New("profile consent required")

type userFitContext struct {
	available bool
	reason    string
	// level por criterio (solo los considerados) y dependencias.
	levels map[string]string
	meta   map[string]models.Criterion
	byID   map[int64]models.Criterion
}

func (s *pgFitService) context(ctx context.Context, userID int64) (*userFitContext, error) {
	consent, err := s.profileRepo.GetConsent(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("fit.context", err)
	}
	if consent == nil {
		return &userFitContext{reason: "no_consent"}, nil
	}
	needs, err := s.profileRepo.GetNeeds(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("fit.context", err)
	}
	if len(needs) == 0 {
		return &userFitContext{reason: "no_profile"}, nil
	}
	catalog, err := s.catalogRepo.GetCatalog(ctx)
	if err != nil {
		return nil, apperr.Wrap("fit.context", err)
	}
	prios, err := s.fitRepo.Priorities(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("fit.context", err)
	}

	essential := map[string]bool{}
	for _, n := range needs {
		for _, k := range s.needs.Essentials[n] {
			essential[k] = true
		}
	}
	needSet := map[string]bool{}
	for _, n := range needs {
		needSet[n] = true
	}

	fc := &userFitContext{available: true, levels: map[string]string{}, meta: map[string]models.Criterion{}, byID: map[int64]models.Criterion{}}
	for _, dim := range catalog {
		for _, cd := range dim.Criteria {
			fc.byID[cd.ID] = cd.Criterion
			fc.meta[cd.Key] = cd.Criterion
			level := ""
			if essential[cd.Key] {
				level = models.LevelEssential
			} else if intersects(cd.ProfileTags, needSet) {
				level = models.LevelPreferred
			}
			switch prios[cd.Key] {
			case models.LevelNotAffects:
				level = ""
			case models.LevelEssential, models.LevelPreferred:
				level = prios[cd.Key]
			}
			if level != "" {
				fc.levels[cd.Key] = level
			}
		}
	}
	return fc, nil
}

func (s *pgFitService) build(fc *userFitContext, rows []models.CriterionAggRow) []FitCriterion {
	byKey := map[string]models.CriterionAggRow{}
	byID := map[int64]models.CriterionAggRow{}
	for _, r := range rows {
		byKey[r.CriterionKey] = r
		byID[r.CriterionID] = r
	}
	keys := make([]string, 0, len(fc.levels))
	for k := range fc.levels {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]FitCriterion, 0, len(keys))
	for _, k := range keys {
		crit := fc.meta[k]
		row, ok := byKey[k]
		if !ok {
			row = models.CriterionAggRow{CriterionID: crit.ID, CriterionKey: k, Prompt: crit.Prompt, ShortLabel: crit.ShortLabel, DependsOnCriterionID: crit.DependsOnCriterionID}
		}
		out = append(out, FitCriterion{
			Key: k, Prompt: crit.Prompt, Level: fc.levels[k],
			Applicable: s.applicable(crit, byID), Row: row,
		})
	}
	return out
}

// applicable: un criterio dependiente no aplica si el criterio del que depende
// tiene exists mayoritariamente falso en el lugar (p. ej. ascensor en un local
// sin desniveles). Sin datos del padre se considera aplicable.
func (s *pgFitService) applicable(c models.Criterion, rows map[int64]models.CriterionAggRow) bool {
	if c.DependsOnCriterionID == nil {
		return true
	}
	p := rows[*c.DependsOnCriterionID]
	defined := p.NYes + p.NNo
	if defined == 0 {
		return true
	}
	return float64(p.NYes)/float64(defined) >= s.cfg.ConsensoNo
}

func (s *pgFitService) ForPlace(ctx context.Context, userID, placeID int64) (*models.FitResult, error) {
	fc, err := s.context(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !fc.available {
		return &models.FitResult{PlaceID: placeID, Available: false, Reason: fc.reason}, nil
	}
	rows, err := s.placeRepo.GetAccessibilityRows(ctx, placeID)
	if err != nil {
		return nil, apperr.Wrap("fit.place", err)
	}
	res := ComputeFit(s.acc, s.build(fc, rows))
	res.PlaceID = placeID
	return &res, nil
}

func (s *pgFitService) ForPlaces(ctx context.Context, userID int64, placeIDs []int64) ([]models.FitResult, error) {
	if len(placeIDs) > MaxFitPlaces {
		return nil, apperr.BadRequest("fit.places", "fit.too_many", "Demasiados lugares en una petición.")
	}
	fc, err := s.context(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]models.FitResult, 0, len(placeIDs))
	if !fc.available {
		for _, id := range placeIDs {
			out = append(out, models.FitResult{PlaceID: id, Available: false, Reason: fc.reason})
		}
		return out, nil
	}
	rows, err := s.placeRepo.GetAggRowsByPlaceIDs(ctx, placeIDs)
	if err != nil {
		return nil, apperr.Wrap("fit.places", err)
	}
	byPlace := map[int64][]models.CriterionAggRow{}
	for _, r := range rows {
		byPlace[r.PlaceID] = append(byPlace[r.PlaceID], r)
	}
	for _, id := range placeIDs {
		res := ComputeFit(s.acc, s.build(fc, byPlace[id]))
		res.PlaceID = id
		out = append(out, res)
	}
	return out, nil
}

func (s *pgFitService) Priorities(ctx context.Context, userID int64) (*models.PrioritiesResponse, error) {
	fc, err := s.context(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !fc.available {
		return nil, ErrFitConsentRequired
	}
	prios, err := s.fitRepo.Priorities(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap("fit.priorities", err)
	}
	needs, _ := s.profileRepo.GetNeeds(ctx, userID)
	essential := map[string]bool{}
	needSet := map[string]bool{}
	for _, n := range needs {
		needSet[n] = true
		for _, k := range s.needs.Essentials[n] {
			essential[k] = true
		}
	}
	items := []models.PriorityItem{}
	keys := make([]string, 0, len(fc.meta))
	for k := range fc.meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := fc.meta[k]
		def := ""
		if essential[k] {
			def = models.LevelEssential
		} else if intersects(c.ProfileTags, needSet) {
			def = models.LevelPreferred
		}
		custom, isCustom := prios[k]
		if def == "" && !isCustom {
			continue // no relacionado con sus necesidades
		}
		level := def
		if isCustom {
			level = custom
		}
		if level == "" {
			level = models.LevelNotAffects
		}
		if def == "" {
			def = models.LevelNotAffects
		}
		items = append(items, models.PriorityItem{CriterionKey: k, Prompt: c.Prompt, Level: level, Default: def, Custom: isCustom})
	}
	return &models.PrioritiesResponse{Items: items}, nil
}

func (s *pgFitService) SetPriority(ctx context.Context, userID int64, req models.SetPriorityRequest) error {
	consent, err := s.profileRepo.GetConsent(ctx, userID)
	if err != nil {
		return apperr.Wrap("fit.set_priority", err)
	}
	if consent == nil {
		return ErrFitConsentRequired
	}
	if err := s.fitRepo.SetPriority(ctx, userID, req.CriterionKey, req.Level); err != nil {
		if errors.Is(err, repositories.ErrUnknownCriterion) {
			return apperr.BadRequest("fit.set_priority", "fit.unknown_criterion", "Criterio desconocido.")
		}
		return apperr.Wrap("fit.set_priority", err)
	}
	return nil
}

func (s *pgFitService) ResetPriorities(ctx context.Context, userID int64) error {
	return s.fitRepo.ResetPriorities(ctx, userID)
}
