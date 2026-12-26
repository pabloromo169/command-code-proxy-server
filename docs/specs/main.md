# Spec — main.go

Punto de entrada: flags + env → `proxy.Proxy` + `server.Server`, banner de arranque y salida por `-version`.

## Tipos que cruzan fronteras

| Tipo | Rol | Fuente |
|---|---|---|
| Flags `-port/-host/-api-key/-api-key-mode/-log-requests/-log-verbose/-log-bodies/-tz/-usage-log/-version` | Contrato CLI (preservar) | `main.go:19-28` |
| Env `COMMANDCODE_API_KEY/API_KEY_MODE/LOG_REQUESTS/LOG_BODIES/LOG_VERBOSE/TZ/USAGE_LOG` | Fallback/sobreescritura de flags | `main.go:31-52` |
| `proxy.Proxy`, `server.Server` | Objetos construidos para arrancar | `main.go:59-92` |
| Banner stdout + `os.Exit(1)` por usage log | Salidas observables del proceso | `main.go:54-57,69-70,79-80,103-135` |

## Comportamiento

| Comportamiento | Entrada | Salida observable | Fuente |
|---|---|---|---|
| `-version` | Flag | Imprime `versionText()` y sale 0 sin abrir servidor | `main.go:54-57` |
| `versionText` con update | `LatestVersion` devuelve más nuevo sin error | `vX (latest: vY)` | `main.go:95-101` |
| `versionText` degradado | Error de red/HTTP o sin update | Solo `v1.0.11` | `main.go:96-99` |
| Env de clave/modo/tz/usage | Flag en default | Env rellena el valor | `main.go:31-36,47-52` |
| Env de logs booleanos | Env presente (`0`/`false` = off, resto on) | **Sobreescribe** el flag siempre que la env exista | `main.go:37-45` |
| Modo por defecto | Sin `-api-key-mode` ni env | `required` (default del flag) normalizado | `main.go:22,60` |
| Clave en banner | Modo `required` sin/con clave; otros modos sin/con clave | Texto por modo; con clave solo prefijo de 5 chars + `…`, nunca completa | `main.go:137-152` |
| Descripción de logs | Combinaciones `LogRequests/Verbose/LogBodies` | `off` / una línea / +verbose / +bodies enmascarados | `main.go:154-165` |
| Usage log vacío | Sin `-usage-log` ni env | Sin logger (`Usage=nil`); chat no escribe JSONL | `main.go:66,76` |
| Error abriendo usage log | Path inválido | Mensaje a stderr y `os.Exit(1)` ( camino duplicado, ver A1) | `main.go:68-71,78-81` |
| Banner completo | Arranque normal | Versión/repo/host/puerto/clave/logs/usage/base URL/endpoints + URL final | `main.go:103-135` |
| Debug | Siempre | `p.Debug=false` fijo (`debugLogging=false`) | `main.go:16,65` |

## Invariantes

- Flags ganan a env en clave/modo/tz/usage; env gana a flags solo en los tres booleanos de log.
- `-version` no abre usage log ni servidor.
- Banner y errores nunca imprimen la clave completa (prefijo ≤5 o `MaskSecret` vía proxy).

## Errores y casos borde

- `-api-key-mode` con valor desconocido: `NormalizeAPIKeyMode` lo lleva a `required` en silencio.
- `COMMANDCODE_LOG_*` con valores raros (`yes`, `2`): todo lo que no sea `0`/`false` es true.
- Puerto/host vacíos: `server` conserva defaults `127.0.0.1:55990`.
- Red caída al imprimir versión: degrada a versión local (sin error visible salvo el texto).

## AMBIGÜEDADES (no dar por bueno; requiere decisión)

| # | Ambigüedad | Fuente | Impacto |
|---|---|---|---|
| A1 | Bloque de usage log **duplicado literal**: abre el mismo path dos veces, `p.Usage` se asigna dos veces y hay dos `defer ul.Close()` (cierre doble del segundo handle; el primero queda abierto hasta salir). | `main.go:66-74` vs `76-84` | Fuga de un descriptor y comportamiento observable confuso. Borrar la copia mantendría un único logger/cierre (equivalente salvo por el handle extra). Requiere tu OK por ser corrección, no solo limpieza. |
| A2 | `repositoryURL` y el checker de versión apuntan al upstream `dev2k6/...`, no al fork. | `main.go:15`; ver spec `update` A1 | El banner enlaza al repo original; coherente con A1 de `update`. |
| A3 | Booleanos de env sobreescriben flags a diferencia del resto de opciones. | `main.go:37-45` vs `31-36,47-52` | `COMMANDCODE_LOG_VERBOSE=false` gana aunque pases `-log-verbose`. Intencionado o descuido: decidir. |
