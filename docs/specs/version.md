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
| Arranque | `init()` | Lanza `fetchVersionFromNPM()` en goroutine y descarta el resultado/error | `version.go:87-92` |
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
| A1 | `init()` descarta el `VersionInfo` fetched: no pobla la caché. El comentario «will retry on first use» es cierto pero el fetch inicial no sirve para nada (solo calienta DNS/TLS). | `version.go:88-91` | Primera petición paga el fetch igualmente; trabajo wasted en arranque. |
| A2 | `http.Get` sin timeout ni contexto cancelable. | `version.go:59` | Paquete de red lento puede bloquear `GetCommandCodeVersion()` (y por tanto la construcción del header upstream). |
| A3 | Fallback devuelve caché caducada indistinguible de fresca. | `version.go:41-45` | Un `x-command-code-version` muy viejo puede persistir si npm cae; el upstream podría rechazarlo como «out of date». |
