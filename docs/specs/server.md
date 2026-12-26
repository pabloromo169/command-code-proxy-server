# Spec — internal/server

Servidor HTTP: registra las rutas del proxy tras el middleware `logger` (una línea resumen por request) y escucha en `Host:Port`.

## Tipos que cruzan fronteras

| Tipo | Rol | Fuente |
|---|---|---|
| `Server{Port, Host string; Proxy *proxy.Proxy; Handler http.Handler}` | Configuración + mux listo para servir/testear | `server.go:17-22` |
| `*proxy.Proxy` | Handlers reales (`HandleChatCompletions`, `HandleModels`, …) | `server.go:27-36` |
| `proxy.SummaryInfo` vía contexto | Puente `logger` → handlers (ID/modelo/clave enmascarada) | `server.go:116-117` |
| `statusRecorder` | Captura status (200 implícito) y bytes (ver A1) | `server.go:71-95` |

## Comportamiento

| Comportamiento | Entrada | Salida observable | Fuente |
|---|---|---|---|
| Defaults | `NewServer(p)` sin setters | `127.0.0.1:55990` | `server.go:13-14,38-43` |
| Setters vacíos ignorados | `SetPort("")` / `SetHost("")` | Conserva el valor anterior | `server.go:47-58` |
| Getters | Tras setters | Devuelven el valor vigente (usado en el banner de `main`) | `server.go:60-68` |
| Ruta health | `GET /health` | 200 `{"status":"ok"}` | `server.go:32-35` |
| Ruta models | `GET /v1/models` | 200 lista OpenAI (delegada a `proxy.HandleModels`) | `server.go:30` |
| Alias chat | `POST /chat/completions` | Mismo handler que `/v1/chat/completions` | `server.go:27-28` |
| Rutas restantes | `/v1/responses`, `/v1/auth/check`, `/opencode-template.jsonc` | Delegadas a `proxy` | `server.go:29-36` |
| Ruta desconocida | Cualquier otra | 404 del `ServeMux` | `server.go:26,44` |
| Status implícito | Handler que solo hace `Write` (sin `WriteHeader`) | Recorder registra 200 para el log resumen | `server.go:82-85,120-122` |
| IP del log | `X-Forwarded-For: a, b` / solo `X-Real-Ip` / ninguno | `a` / real-ip / host de `RemoteAddr` (o `RemoteAddr` entero si no parsea) | `server.go:98-110` |
| Log resumen | `p.LogRequests=true` | Una línea `LogSummary` por request; con `false`, ninguna | `server.go:123-132` |
| Flush | `Flush()` sobre recorder | Delega si el writer subyacente es `http.Flusher`; si no, no-op | `server.go:91-95` |
| Arranque real | `Start()` | `ListenAndServe(Host:Port)`; error → `log.Fatalf` (termina el proceso) | `server.go:137-142` |

## Invariantes

- Todo handler público pasa por `logger` (incl. `/health`): crea `SummaryInfo`, lo inyecta en contexto y emite el resumen con el status capturado.
- `Handler` queda listo sin abrir socket (testeable con `httptest.ResponseRecorder`).
- Puerto/host nunca quedan vacíos por setters con cadena vacía.

## Errores y casos borde

- `RemoteAddr` sin puerto (`"1.2.3.4"`): `SplitHostPort` falla → se devuelve tal cual.
- `X-Forwarded-For` con espacios: primer elemento recortado.
- Handler que llama `WriteHeader` dos veces: gana la primera en el recorder (la segunda llega al writer real, que la ignora).

## AMBIGÜEDADES (no dar por bueno; requiere decisión)

| # | Ambigüedad | Fuente | Impacto |
|---|---|---|---|
| A1 | `statusRecorder.bytes` se acumula pero nunca se lee (el log resumen no incluye bytes; `proxy` loguea verbose aparte). Campo muerto o telemetría eliminada a medias. | `server.go:73,87` | Ruido/falsa sensación de observabilidad; borrarlo no cambiaría comportamiento observable hoy. |
| A2 | `/chat/completions` (alias sin `/v1`) existe pero `AGENTS.md` solo lista `/v1/...`. | `server.go:28` | Superficie no documentada; clientes antiguos podrían depender de ella. |
| A3 | `Start()` con `log.Fatalf` dentro de librería: imposible de testear/encadenar sin matar el proceso. | `server.go:140` | Acopla arranque a terminación abrupta; mover el `Fatalf` a `main` cambiaría quién decide. |
