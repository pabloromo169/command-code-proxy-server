# Spec — internal/api

Paquete de solo tipos (sin funciones ni I/O): define el contrato JSON en las dos fronteras del proxy.

## Tipos que cruzan fronteras

| Tipo | Frontera | Fuente |
|---|---|---|
| `OpenAIChatRequest`, `OpenAIResponsesRequest`, `OpenAIMessage`, `OpenAITool`, `ToolFunction` | Cliente OpenAI → proxy (`/v1/chat/completions`, `/v1/responses`) | `openai.go:11-46,61-80` |
| `OpenAIChatResponse`, `OpenAIChoice`, `OpenAIModel/List`, `OpenAIUsage`, `OpenAIResponsesResponse` | Proxy → cliente OpenAI (JSON/SSE convertido en `proxy`) | `openai.go:48-59,82-110` |
| `CCRequestBody{Config, Memory, Taste, Skills, Params, ThreadID}` | Proxy → upstream `POST /alpha/generate` | `commandcode.go:50-57` |
| `CCConfig`, `CCChatParams`, `CCMessage`, `CCContentPart`, `CCToolOutput` | Estructura del body upstream | `commandcode.go:5-48` |
| `CCStreamEvent` | Upstream NDJSON → `proxy.StreamResponse` | `commandcode.go:59-82` |

## Comportamiento (contrato wire)

| Comportamiento | Entrada | Salida observable | Fuente |
|---|---|---|---|
| Request cliente: `model/messages/tools/system` | JSON entrante | Campos preservados; `Tools`/`Content` como `any`/`[]any` sin validar forma | `openai.go:11-27` |
| `max_tokens` / `max_completion_tokens` | Ambos presentes | Ambos viajan; el clamp a 200k se aplica en `proxy`, no aquí | `openai.go:19-20`; clamp en `proxy.go` (BuildRequest) |
| Response no-stream | `OpenAIChatResponse` construido en proxy | `choices[].message{role,content,tool_calls}` + `usage` omitido si `usage == nil` (`omitempty`) | `openai.go:48-54` |
| Model list | `OpenAIModelList` en `HandleModels` | `object:"list"`, cada modelo con `id/object/owned_by/context_length/max_output_tokens/pricing` | `openai.go:82-110`; emisión en `proxy.go HandleModels` |
| Body upstream | `CCRequestBody` marshaled | `config{workingDir,date,environment,structure,...}` + `params{model,messages,tools,system,max_tokens,temperature,stream}` + `threadId`. `ContentPart` omite punteros nil (`omitempty` en `*string`/`any`/`*CCToolOutput`) | `commandcode.go:10-57` |
| Stream upstream | Línea NDJSON | `type` discrimina: `text-delta`, `reasoning-*`, `tool-call`, `finish`/`finish-step` con `totalUsage`, `error` con `statusCode *int` opcional | `commandcode.go:59-82` |
| Responses (cliente) | `OpenAIResponsesRequest{model,input,instructions,tools,...}` | `input` como `any` (string o array según cliente); conversión a chat en `proxy` | `openai.go:61-80` |

## Invariantes

- `omitempty` en punteros de `CCContentPart` evita enviar claves vacías al upstream; `content` de `CCMessage`/`OpenAIMessage` nunca lleva `omitempty`.
- `OpenAIUsage.PromptTokensDetails *struct` opcional: solo presente si el proxy lo rellena.
- Sin validación en este paquete: cualquier JSON válido en un campo `any` pasa; la forma la garantiza `proxy.ConvertMessages`/upstream.

## Errores y casos borde

- JSON entrante con campos desconocidos: ignorados por `encoding/json` (sin `DisallowUnknownFields` en el proxy).
- `Content` como string vs array: ambos decodifican en `any`; el proxy normaliza.
- `stream:false` en `CCChatParams`: el proxy lo fuerza a `true` (ver spec de `proxy`); el tipo permite `false`.

## AMBIGÜEDADES

| # | Ambigüedad | Fuente | Impacto |
|---|---|---|---|
| A1 | `OpenAIModel.MaxOutputTokens` usa tag `json:"max_output_tokens"` pero el campo es `int` sin `omitempty`: siempre presente (0 si no se rellena). | `openai.go:101` | Correcto hoy porque `HandleModels` lo rellena siempre; si faltara, saldría `0`. |
| A2 | `CCStreamEvent.TotalUsage.InputTokenDetails` vs `CachedInputTokens` duplican info de caché con distinta fuente (upstream). | `commandcode.go:76-80` | El proxy debe elegir una; riesgo de doble conteo si se suman (ver spec `proxy`). |
| A3 | `OpenAIResponsesRequest.Input any` sin tipo: acepta string/array/objeto; la conversión vive en `proxy`. | `openai.go:65` | Forma no garantizada por tipos; un `input` inesperado llega a conversación como vacío (verificar en `proxy`). |
