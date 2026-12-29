package services

import "accesspath/internal/models"

// decisiveFirst se queda con los criterios imprescindibles (is_blocking) que
// aun no tienen respuestas suficientes o cuya gente no se pone de acuerdo. Si
// no queda ninguno, devuelve los candidatos tal cual. Conserva el orden del
// catalogo para que la primera tanda sea siempre la misma: entrada, aseo
// adaptado y paso interior.
//
// Se llama en Next despues del filtro de starters y ANTES de ordenar por score.
// Cuando pending es true hay que coger el primero, sin sorteo entre top_k.
func decisiveFirst(candidates []candidate, defined func(models.Criterion) int, conflict func(models.Criterion) bool, enough int) (out []candidate, pending bool) {
	for _, c := range candidates {
		if c.criterion.IsBlocking && (defined(c.criterion) < enough || conflict(c.criterion)) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return candidates, false
	}
	return out, true
}
