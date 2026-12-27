# Spec — internal/update

Aviso de nueva versión: compara `appVersion` local contra los tags de GitHub. Único caller: `main.go:96` (`versionText`).

## Tipos que cruzan la frontera

| Tipo | Rol | Fuente |
|---|---|---|
| `current string` (p. ej. `v1.0.11`) | Entrada desde `main.appVersion` | `update.go:18` |
| `(latest string, hasUpdate bool, err error)` | Salida observable; `main` la formatea como `vX (latest: vY)` | `update.go:18,40`; consumo `main.go:96` |
| `tagResponse{Name string}` | Wire `GET /repos/{owner}/{repo}/tags` | `update.go:14-16` |
| `[3]int` de `parseVersion` | Comparación mayor/menor por componentes | `update.go:70-79` |

## Comportamiento

| Comportamiento | Entrada | Salida observable | Fuente |
|---|---|---|---|
| Hay tag más nuevo | Tags incluye `v1.0.12` y `current=v1.0.11` | `("v1.0.12", true, nil)` | `update.go:40,56-68` |
| Al día o más viejo | Tag máximo `<= current` | `(latest, false, nil)` | `update.go:40` |
| Sin tags válidos | Lista vacía o todos `name==""` | `("", false, nil)`; `main` muestra solo la versión local | `update.go:35-38,43-48` |
| Error de red / timeout 5s | `client.Get` falla | `("", false, err)` | `update.go:19-22` |
| HTTP ≠ 200 | Status distinto de 200 (p. ej. 403 rate-limit) | `("", false, fmt.Errorf("github tags returned %d"))` | `update.go:26-28` |
| JSON inválido | 200 con cuerpo no-JSON | `("", false, err)` de decode | `update.go:30-33` |
| Parseo de versión | `v1.2`, `1.2.3.4`, `V2.0.0`, `v1.0.x`, `nightly` | Minúsculas, sin `v` inicial, máx. 3 componentes; no-numérico → 0 (`Atoi` ignorado). `1.2` ≡ `1.2.0`; `v1.0.x` ≡ `1.0.0`; `nightly` ≡ `0.0.0` | `update.go:70-79` |
| `current` vacío | `current=""` | Parsea a `0.0.0`; cualquier tag `>0.0.0` da `hasUpdate=true` | `update.go:57-58,70-79` |

## Invariantes

- Timeout duro de 5 s en el cliente HTTP (a diferencia de `internal/version`).
- `latestTag` ignora entradas con `Name==""`; el resto compite por `compareVersion` (no por orden de la API).
- Nunca devuelve `hasUpdate=true` junto con `err != nil`.

## Errores y casos borde

- Rate-limit de GitHub (403 sin token): error propagado, `main` degrada a mostrar versión local sin aviso.
- Tags con sufijo (`v1.0.11-beta`): `Atoi("11-beta")` falla → 0, es decir `1.0.0` a efectos de comparación.
- Tags duplicados: gana el primero maximal; irrelevante para el resultado.

## AMBIGÜEDADES (no dar por bueno; requiere decisión)

| # | Ambigüedad | Fuente | Impacto |
|---|---|---|---|
| A1 | `tagsURL` apunta al repo **upstream** (`dev2k6/command-code-proxy-server`), no al fork (`pabloromo169/...`). El aviso compara contra tags del proyecto original, abandonado en v1.0.7 según `AGENTS.md`. | `update.go:12` | Un fork en v1.0.11 nunca verá aviso de sus propias releases; sí vería un hypothetical tag upstream mayor. Decidir si es intencionado. |
| A2 | **Resuelto**: `latestTag` descarta tags con componentes no numéricos entre los 3 primeros (`v9999.x`, `nightly`, `v9.9.9-beta`); `v1.2` y `v1.0.11.4` siguen válidos. `parseVersion` sin cambios. | `update.go:47,57-71` | — |
