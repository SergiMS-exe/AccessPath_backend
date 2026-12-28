package catalog

import (
	"regexp"
	"strings"
)

// Las expresiones deben coincidir con accesspath.place_category definida en
// db/migrations/000022_place_category_filters.up.sql. Se usan en Go para
// filtrar resultados de proveedores que no implementan SearchWithCategories y
// como referencia en los tests de paridad con la funcion SQL.
var (
	cafeCategoryRe       = regexp.MustCompile(`(^|[._ -])(cafe|cafeteria|coffee|coffee_shop|coffeehouse|tea_room)([._ -]|$)`)
	restaurantCategoryRe = regexp.MustCompile(`(restaurant|restaurante|food|fast_food|pizza|tapas|(^|[._ -])bar([._ -]|$)|(^|[._ -])pub([._ -]|$))`)
	hotelCategoryRe      = regexp.MustCompile(`(hotel|hostel|lodging|motel|bed_and_breakfast|guest_house)`)
	museumCategoryRe     = regexp.MustCompile(`(museum|museo)`)
	theaterCategoryRe    = regexp.MustCompile(`(theater|theatre|teatro|cinema|performing_arts)`)
	libraryCategoryRe    = regexp.MustCompile(`(library|biblioteca)`)
	mallCategoryRe       = regexp.MustCompile(`(^|[._ -])(mall|shopping_center|shopping_centre)([._ -]|$)`)
	pharmacyCategoryRe   = regexp.MustCompile(`(pharmacy|farmacia|drugstore)`)
	hospitalCategoryRe   = regexp.MustCompile(`(hospital|clinic|medical_center|medical_clinic|medical_office|medical_group|medical_practice|^medical$|(^|[._ -])(doctor|dentist)([._ -]|$))`)
	transportCategoryRe  = regexp.MustCompile(`(transport|transit|station|airport|(^|[._ -])(bus|train|metro|taxi|parking|ferry)([._ -]|$))`)
	parkCategoryRe       = regexp.MustCompile(`((^|[._ -])park([._ -]|$)|parque|garden|playground)`)
	shopCategoryRe       = regexp.MustCompile(`(shop|store|tienda|supermarket|market|bakery|clothing)`)
)

// PlaceCategory normaliza una categoria cruda de un proveedor externo a la
// lista cerrada de place.category. Lo desconocido queda en "other".
func PlaceCategory(raw string) string {
	raw = strings.ToLower(raw)
	if strings.TrimSpace(raw) == "" {
		return "other"
	}
	switch {
	case cafeCategoryRe.MatchString(raw):
		return "cafe"
	case restaurantCategoryRe.MatchString(raw):
		return "restaurant"
	case hotelCategoryRe.MatchString(raw):
		return "hotel"
	case museumCategoryRe.MatchString(raw):
		return "museum"
	case theaterCategoryRe.MatchString(raw):
		return "theater"
	case libraryCategoryRe.MatchString(raw):
		return "library"
	case mallCategoryRe.MatchString(raw):
		return "mall"
	case pharmacyCategoryRe.MatchString(raw):
		return "pharmacy"
	case hospitalCategoryRe.MatchString(raw):
		return "hospital"
	case transportCategoryRe.MatchString(raw):
		return "transport"
	case parkCategoryRe.MatchString(raw):
		return "park"
	case shopCategoryRe.MatchString(raw):
		return "shop"
	default:
		return "other"
	}
}

// MatchesCategory indica si la categoria cruda normaliza a alguna de las
// categorias pedidas.
func MatchesCategory(raw string, categories []string) bool {
	if len(categories) == 0 {
		return true
	}
	cat := PlaceCategory(raw)
	for _, c := range categories {
		if c == cat {
			return true
		}
	}
	return false
}
