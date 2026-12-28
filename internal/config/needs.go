package config

import (
	"encoding/json"
	"log"
	"os"
)

// NeedsConfig fija que criterios son imprescindibles por defecto para cada
// necesidad. Es una propuesta inicial editable sin recompilar.
type NeedsConfig struct {
	Essentials map[string][]string `json:"essentials"`
}

func defaultNeedsConfig() *NeedsConfig {
	return &NeedsConfig{Essentials: map[string][]string{
		"silla":              {"acceso.entrada", "acceso.puerta", "movilidad_interior.circulacion", "aseos.existe"},
		"movilidad_reducida": {"acceso.entrada", "movilidad_interior.circulacion"},
		"ceguera":            {"ceguera.perro_guia"},
		"baja_vision":        {"sensorial_env.luz"},
		"auditiva":           {"auditiva.avisos_visuales"},
		"sensorial":          {"sensorial_env.ruido"},
		"cognitiva":          {"sensorial_env.espacio_tranquilo"},
	}}
}

// LoadNeedsConfig lee config/needs.json (o NEEDS_CONFIG_PATH); si falla usa los
// valores por defecto.
func LoadNeedsConfig(path string) *NeedsConfig {
	data, err := os.ReadFile(path) //nolint:gosec // ruta de configuracion propia
	if err != nil {
		log.Printf("necesidades: no se pudo leer %q, usando valores por defecto: %v", path, err)
		return defaultNeedsConfig()
	}
	cfg := &NeedsConfig{}
	if err := json.Unmarshal(data, cfg); err != nil || len(cfg.Essentials) == 0 {
		log.Printf("necesidades: JSON invalido en %q, usando valores por defecto", path)
		return defaultNeedsConfig()
	}
	return cfg
}
