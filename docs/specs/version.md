# Spec — internal/version

Paquete que resuelve la versión del CLI `command-code` publicada en npm para la cabecera `x-command-code-version`. Único caller: `internal/proxy/proxy.go:173`.

## Tipos que cruzan la frontera

| Tipo | Rol | Fuente |
|---|---|---|
| `VersionInfo{Version string, LastUpdated time.Time}` | Estado interno cacheado (no exportado fuera salvo el struct) | `version.go:13` |
| `string` de `GetCommandCodeVersion()` | Único dato observable hacia `proxy` | `version.go:27` |
| Estado global `versionInfo` + `RWMutex` | Caché en memoria, TTL 30 min | `version.go:18-23` |

## Comportamiento

| Comportamiento | Entrada | Salida observable | Fuente |
|---|---|---|---|
| Caché fresca | `GetCommandCodeVersion()` con caché `<30m` | Devuelve `Version` cacheada sin red | `version.go:33-35` |
| Caché caducada / vacía + fetch OK | `GET https://registry.npmjs.org/command-code/latest` → 200 + `{"version":"X"}` | Guarda en caché y devuelve `X` | `version.go:38,49-54,80-83` |
| Fetch falla + hay caché (caducada) | Error de red / HTTP ≠200 / JSON inválido / sin campo `version` | Devuelve la versión cacheada antigua | `version.go:39-45` |
| Fetch falla + sin caché | Idem sin poblar nunca | Devuelve `"unknown"` (nunca cadena vacía) | `version.go:46` |
| Arranque | Sin `init()` | Sin fetch al arrancar; el primer uso busca y cachea | `version.go` (init eliminado) |
| HTTP ≠ 200 | Status distinto de 200 | Error con cuerpo leído (`npm registry returned %d: %s`) | `version.go:65-68` |
| JSON sin `version` string | 200 pero campo ausente/no-string | Error `version field not found or invalid` → fallback caché/`unknown` | `version.go:70-78` |

## Invariantes

- Nunca devuelve `""` en el camino feliz ni en error (fallback `"unknown"`).
- Caché con TTL 30 min (`versionCacheDuration`); la lectura fresca no toca red.
- Concurrencia: lecturas con `RLock`, escritura con `Lock`.

## Errores y casos borde

- Red caída, DNS, timeout de transporte: `http.Get` sin `Client.Timeout` → puede colgar hasta el dialer por defecto.
- Registry devuelve HTML / JSON roto: error de parseo → fallback.
- `version` presente pero no-string (número/objeto): tratado como error.
- Dos llamadas simultáneas con caché caducada: ambas pueden fetchear (sin singleflight).

## AMBIGÜEDADES (no dar por bueno; requiere decisión)

| # | Ambigüedad | Fuente | Impacto |
|---|---|---|---|
| A1 | **Resuelto**: `init()` eliminado; sin fetch desperdiciado al arrancar. | `version.go` | — |
| A2 | **Resuelto**: `httpClient` con `Timeout: 5s` (seam `var` análogo a `registryURL`); test con servidor lento y timeout de 50 ms. | `version.go:28-29,65` | — |
| A3 | **Aceptado sin límite (D3)**: el fallback devuelve la caché caducada aunque el upstream la rechace como «out of date»; se acepta. | `version.go:41-45` | — |
