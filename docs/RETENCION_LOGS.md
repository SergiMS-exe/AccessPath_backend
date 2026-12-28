# Retención de logs de aplicación

La API escribe un registro por petición (`http_request`) con: método, ruta
(sin query string), estado, latencia, identificador de petición y la red del
cliente reducida (IPv4 a /24, IPv6 a /48).

**No se registran**: coordenadas (`lat`, `lng`), textos de búsqueda, cabeceras,
cuerpos, tokens ni necesidades de accesibilidad.

## Plazo configurable

`LOG_RETENTION_DAYS` (por defecto 30) documenta el plazo máximo de
conservación. La API escribe en stdout; el borrado lo aplica quien recoge los
logs. Con Docker, usar rotación del driver `local`/`json-file`:

```yaml
logging:
  driver: local
  options: { max-size: "20m", max-file: "10" }
```

y, si hay colector central (Loki, ELK…), configurar allí la retención con el
mismo valor.

[PENDIENTE: plazo definitivo de conservación acordado con el responsable del tratamiento]
