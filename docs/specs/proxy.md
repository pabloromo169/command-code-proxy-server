# Spec — internal/proxy

Núcleo del proxy: convierte OpenAI ↔ CommandCode, resuelve claves, llama a `/alpha/generate` siempre en streaming y convierte el NDJSON de vuelta a SSE/JSON.

## Tipos que cruzan fronteras

| Tipo | Rol | Fuente |
|---|---|---|
| `Proxy{APIKey, APIKeyMode, BaseURL, Client, Debug, LogRequests, Verbose, LogBodies, Usage}` | Estado/configuración; `Client.Timeout=300s`, `BaseURL=https://api.commandcode.ai` por defecto | `proxy.go:84-104` |
| `api.OpenAIChatRequest` → `api.CCRequestBody` | Entrada cliente → body upstream (`BuildRequest`) | `proxy.go:107-161` |
| `api.CCStreamEvent` (NDJSON) → `OpenAIChatResponse` SSE/JSON | Vuelta upstream → cliente | `proxy.go:595,825` |
| `Credential{Source, Key}` | Fuentes donde apareció una clave (header/query/cookie/body) | `credentials.go:44-47,52` |
| `UsageRecord` (JSONL) | Telemetría sin claves ni contenido | `usagelog.go:13-29` |
| `SummaryInfo` vía contexto | Puente middleware `server` → handlers para la línea de log resumen | `logsummary.go:17-39` |

## Comportamiento

| Comportamiento | Entrada | Salida observable | Fuente |
|---|---|---|---|
| Modo de clave inválido/vacío | `NormalizeAPIKeyMode(mode)` | `required` (default); `server/client/auto` válidos case-insensitive | `proxy.go:363-374` |
| Resolución `required` | Cualquier clave servidor | Siempre la del cliente (`source=client`) | `proxy.go:336-337` |
| Resolución `auto` | Cliente `user_*` / vacía / otra + servidor | Cliente si `user_*` o sin servidor; si no, servidor | `proxy.go:350-359` |
| Resolución `server`/`client` | Clave preferida vacía | Cae a la otra fuente | `proxy.go:338-347` |
| Sanitizado de clave | Comillas, `Bearer` repetido, espacios/ZW | Solo la clave limpia | `proxy.go:277-302` |
| Fuentes de clave | Headers > query > cookies > body (orden de `CredentialSources`) | `requestAPIKey`: primer header `user_*`, si no la primera fuente | `credentials.go:52-94`; `proxy.go:306-317` |
| Sin clave / placeholder / formato | Chat sin clave, `user_CHANGEME`, o no-`user_` en `required` | 401 con mensaje accionable, sin llamar upstream | `proxy.go:480-504` |
| JSON inválido / sin mensajes | Body roto o `messages:[]` | 400 `invalid_request_error` | `proxy.go:510-525` |
| Método no POST | GET a chat/responses | 405 | `proxy.go:441,972` |
| Defaults de generación | Sin temperature/max | `temperature=0.3`, `max_tokens=64000`; `max_completion_tokens` gana a `max_tokens`; clamp `≤200000`, `≤0→64000` | `proxy.go:112-129` |
| Siempre streaming upstream | Cualquier request cliente (stream o no) | `params.stream=true`; cabeceras CLI (`User-Agent: cli`, `x-session-id=threadId`, …) | `proxy.go:148-155,170-199` |
| Upstream ≠200 | 401/403/429/5xx del upstream | 401 con fingerprint y fuente (se conserva); rate-limit/cuota → 429 (`rate_limit_error` con `Retry-After` parseable / `insufficient_quota`); resto: mismo 4xx o 502, cuerpo redactado (`RedactSecrets`). En stream, con cabeceras 200 ya enviadas, un evento de error NDJSON no cambia el status: solo log/clasificación | `proxy.go:555-615,74-105` |
| Stream cliente | NDJSON `text-delta/reasoning/tool-*/finish` | SSE `chat.completion.chunk`, rol `assistant` solo en el primer delta, uso final, `[DONE]`; respeta cancelación de contexto | `proxy.go:595-816` |
| No-stream cliente | Mismo NDJSON | Un único JSON; `finish_reason=tool_calls` y `content=nil` si hubo tool calls | `proxy.go:825-969` |
| Finish reason | `tool_calls/length/content_filter`/otro | `tool_calls/length/content_filter/stop` | `proxy.go:70-81` |
| Uso/caché | `totalUsage` con `cachedInputTokens=0` + detalle | Caché desde `inputTokenDetails.cacheReadTokens`; nunca suma ambos | `proxy.go:412-437` |
| Conversión mensajes | String, partes, `tool` role, assistant+tool_calls, content vacío/null en histórico, imagen en modelo vision/no-vision/remota | `text` / `tool-result` (`error-text` si prefijo `Error:`) / `tool-call` deduplicado por ID; no-tool vacío → un part `text` vacío, nunca `content:null`; imagen → parte estructurada `image`+`mimeType` solo en modelos vision, marcador corto sin base64 en text-only/remoto; nunca data URL como texto | `convert.go:12-78,205-291` |
| Conversión tools | `function` con/sin `parameters`, otros tipos | `{name,input_schema[,description]}`; schema vacío por defecto; no-function pasa tal cual; sin tools → `[]` | `convert.go:80-121` |
| System | Varios `system`/`developer` | Concatenados con `\n`, fuera de `messages` | `convert.go:294-308` |
| Alias de modelo | `deepseek-v4-pro`, `DeepSeek V4.1 Flash`, `deepseek-v41-flash`, desconocido | ID completo / misma entrada si no hay alias | `model.go:155-164` |
| `/v1/models` | GET | Lista fija con `max_output_tokens=200000` y pricing (free: pricing vacío) | `proxy.go:1136-1235` |
| `/v1/auth/check` | Sin clave / placeholder / clave inválida / válida (upstream falso 400) | `valid/source/fingerprint/matches_reference`; en `required` sin cliente pero con servidor: diagnóstico `used_for_chat=false` | `proxy.go:1086-1134` |
| `/v1/responses` | `input` string/array, `instructions` | Reescribe a chat y delega en `HandleChatCompletions`; conserva clave hallada en el body original vía header | `proxy.go:971-1084` |
| Template opencode | GET/POST, fichero con clave real | GET 200 con `apiKey` forzado a `user_CHANGEME`; POST 405; sin fichero 404 | `template.go:29-45` |
| Usage log | Record sin timestamp | `ts` UTC RFC3339Nano rellenado; línea JSONL append; `nil` logger no-op seguro | `usagelog.go:45-62` |
| Fingerprint/máscara | Clave cualquiera | `MaskSecret`: `user_… fp=<8 hex> len=N` (o `empty`/`***`); nunca la clave completa | `credentials.go:17-36` |
| Zona horaria de logs | `-tz`/env vía `SetLogTimezone` | IANA/`Local`/`UTC`/`+HH:MM`; desconocido → `Local` | `logsummary.go:41-73` |

## Invariantes

- Upstream siempre `stream:true` y con identidad CLI (headers); sin `x-session-id` vacío si hay `threadId`.
- Ningún log (summary, verbose, usage, errores) contiene la clave completa: solo `MaskSecret`/fingerprint.
- Ningún data URL de imagen viaja como texto: solo parte estructurada `image` en modelos vision; marcador sin base64 en el resto (incl. system/developer y tool).
- `max_tokens` upstream `∈ [1,200000]` con defaults 64000.
- Tool calls del assistant no se duplican si ya venían como partes de contenido.
- Bodies de respuesta upstream siempre cerrados (`defer ccResp.Body.Close()` en handlers; `defer resp.Body.Close()` en `CheckAPIKey`).

## Errores y casos borde

- Body cliente >64MiB: `LimitReader` trunca en silencio → JSON inválido → 400.
- Línea NDJSON corrupta: se ignora (`continue`) en stream y no-stream.
- Lectura NDJSON sin límite por línea (`bufio.Reader.ReadBytes`, entrega también la última línea sin salto final); el antiguo `bufio.Scanner` con tope de 1 MiB descartaba líneas mayores sin error visible.
- Evento `error` en stream: solo se loguea en verbose; no altera la respuesta ya iniciada.
- `arguments` de tool no-JSON: viaja como `{"arguments": "<raw>"}`.
- Modelo desconocido: pasa tal cual al upstream (error allí, mapeado como arriba).
- `tool-input-delta` sin start previo (stream): crea índice nuevo; en no-stream sin buffer se ignora el buffer pero suma argumentos si hay índice.

## AMBIGÜEDADES (no dar por bueno; requiere decisión)

| # | Ambigüedad | Fuente | Impacto |
|---|---|---|---|
| A1 | **Resuelto (D5)**: `NewProxy` usa `NormalizeAPIKeyMode("")` (`required`), el mismo default que `main`. | `proxy.go:100,363-374` | — |
| A2 | **Resuelto (D4)**: `requestAPIKey` devuelve la primera clave válida `user_*` recorriendo `CredentialSources` (headers > query > cookies > body); si ninguna es válida, la primera encontrada o `""`. | `proxy.go:306-319` | — |
| A3 | **Resuelto**: `maskAPIKey` eliminado; los mensajes 401 usan `MaskSecret` como el resto de logs. | `proxy.go:266,501`; `credentials.go:24-36` | — |
| A4 | **Resuelto (D7)**: `NonStreamResponse(ctx, …)` chequea `ctx.Done()` en cada iteración y devuelve el usage parcial acumulado, como `StreamResponse`. | `proxy.go:583,819,832-845` | — |
| A5 | **Aclarada como intencional**: `strPtr` (nil si vacío) y `ptr[T]` (nunca nil) tienen semántica wire distinta; no fusionar (sustituir uno por otro en partes vacías cambiaría el wire, `omitempty` no aplica a puntero no-nil). | `convert.go:134-139`; `proxy.go:271` | — |
| A6 | **Resuelto**: README corregido; el endpoint devuelve config mínima solo con `$schema` + `providers.commandcode` y placeholder `user_CHANGEME`. | `README.md:245,430`; `template.go:29-45` | — |
