// Package textsearch construye la preseleccion de candidatos del buscador, que
// comparten el catalogo externo y los lugares propios.
package textsearch

import (
	"fmt"
	"strings"
)

const (
	// maxPerBranch acota las filas que cada rama aporta a la ordenacion. Sin
	// este tope un termino comun ("cafeteria") obligaba a puntuar y ordenar
	// miles de filas para devolver diez.
	maxPerBranch = 300
	// maxFuzzy es mayor porque la rama por parecido no tiene preferencia entre
	// sus filas: con pocas, el nombre mas parecido podria quedarse fuera.
	maxFuzzy = 1000
	// maxWords limita las condiciones por palabra de una consulta larga.
	maxWords = 6
)

// Source describe la tabla en la que se busca. Son fragmentos SQL fijos del
// codigo, nunca texto del usuario.
type Source struct {
	Table string // tabla con alias, p. ej. "place p"
	Alias string // alias usado en Table
	Key   string // columnas de la clave, p. ej. "source, id"
	Where string // filtros comunes a todas las ramas
}

// Candidates devuelve las CTE `lit` y `cand` (claves de las filas candidatas) y
// los argumentos ampliados. args[0] debe ser el texto buscado ($1).
//
// Ramas: nombre igual, nombre que empieza por el texto, nombre que lo contiene,
// nombre con todas las palabras en cualquier orden, direccion que lo contiene
// y nombre parecido (erratas). La ultima es la mas cara y solo se ejecuta si
// ningun nombre contiene el texto. Cada rama tiene su propio LIMIT para que el
// nombre exacto nunca quede fuera por culpa de coincidencias mas debiles.
func Candidates(src Source, query string, args []any) (string, []any) {
	name := src.Alias + ".search_name"
	address := src.Alias + ".search_address"
	const text = "accesspath.normalize_text($1)"
	const pattern = "accesspath.like_escape(" + text + ")"

	cols := strings.Split(src.Key, ",")
	for i := range cols {
		cols[i] = src.Alias + "." + strings.TrimSpace(cols[i])
	}
	key := strings.Join(cols, ", ")
	branch := func(cond string, limit int) string {
		return fmt.Sprintf("(SELECT %s FROM %s WHERE %s AND %s LIMIT %d)", key, src.Table, src.Where, cond, limit)
	}

	literal := []string{
		branch(name+" = "+text, maxPerBranch),
		branch(name+" LIKE "+pattern+` || '%' ESCAPE '\'`, maxPerBranch),
		branch(name+" LIKE '%' || "+pattern+` || '%' ESCAPE '\'`, maxPerBranch),
	}
	if words := strings.Fields(query); len(words) > 1 {
		if len(words) > maxWords {
			words = words[:maxWords]
		}
		conds := make([]string, 0, len(words))
		for _, w := range words {
			args = append(args, w)
			conds = append(conds, fmt.Sprintf(
				`%s LIKE '%%' || accesspath.like_escape(accesspath.normalize_text($%d)) || '%%' ESCAPE '\'`,
				name, len(args)))
		}
		literal = append(literal, branch(strings.Join(conds, " AND "), maxPerBranch))
	}

	return "lit AS MATERIALIZED (" + strings.Join(literal, " UNION ") + "),\n" +
		"cand AS MATERIALIZED (SELECT * FROM lit UNION " +
		branch(address+" LIKE '%' || "+pattern+` || '%' ESCAPE '\'`, maxPerBranch) + " UNION " +
		branch("NOT EXISTS (SELECT 1 FROM lit) AND "+name+" %> "+text, maxFuzzy) + ")", args
}
