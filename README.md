# CommandCode Proxy Server

OpenAI-compatible proxy server for the CommandCode API. It exposes `/v1/chat/completions` and `/v1/models` endpoints so OpenAI-compatible clients can call CommandCode models through a local HTTP server.

Forked from [dev2k6/command-code-proxy-server](https://github.com/dev2k6/command-code-proxy-server).

## Features

- OpenAI-compatible chat completions endpoint
- Streaming and non-streaming responses
- OpenAI-compatible model list endpoint
- Short model name mapping
- Optional default API key from CLI
- Per-request API key via `Authorization` header
- Configurable host and port
- Checks GitHub tags for a newer proxy version and displays it next to the current version

## Requirements

- Go 1.26.2 or newer

## Run

```bash
go run main.go
```

Default server address:

```text
http://127.0.0.1:55990
```

## CLI options

```bash
go run main.go [options]
```

| Option | Default | Description |
| --- | --- | --- |
| `-host` | `127.0.0.1` | Host to bind the server to |
| `-port` | `55990` | Port to run the server on |
| `-api-key` | `COMMANDCODE_API_KEY` env var | Optional fallback key (`/v1/auth/check` in required mode) |
| `-api-key-mode` | `required` | `required`, `auto`, `server` or `client` key selection |
| `-log-requests` | `true` | Log one summary line per request |
| `-log-verbose` | `false` | Add masked detailed request records |
| `-log-bodies` | `false` | Include masked bodies in verbose records |
| `-tz` | host zone | IANA zone for log timestamps, e.g. `Europe/Madrid` (env: `COMMANDCODE_TZ`) |
| `-version` | `false` | Print version and exit |

Examples:

```bash
# Run on default host and port
go run main.go

# Run on a custom port
go run main.go -port 8080

# Expose on all interfaces
go run main.go -host 0.0.0.0

# Use a default API key for all requests that do not include Authorization
go run main.go -api-key your-commandcode-api-key

# Print version
go run main.go -version

# Log timestamps in a specific timezone
go run main.go -tz Europe/Madrid
COMMANDCODE_TZ=America/New_York go run main.go
```

## Build

Build for the current platform:

```bash
go build -o bin/command-code-proxy
```

Cross-compile for Windows and Linux:

```bash
GOOS=windows GOARCH=amd64 go build -o bin/command-code-proxy.exe
GOOS=linux GOARCH=amd64 go build -o bin/command-code-proxy
```

## API key behavior

The proxy **requires every caller to send its own CommandCode API key**. There is
no shared default key, so one person's key is never spent by another person's
requests. Keys start with `user_` and are created at
https://commandcode.ai/settings/keys.

The key is read from these headers, in this order:

1. `Authorization: Bearer <key>`
2. `X-Api-Key: <key>`
3. `Api-Key: <key>`

Without a key, or with a placeholder such as `sk-...`, the proxy answers
`401` before contacting CommandCode.

Before sending, keys are cleaned of common copy/paste damage: surrounding
quotes, duplicated `Bearer` prefixes, whitespace, newlines and zero-width
characters. The proxy never logs a full key — only a fingerprint such as
`user_… (len=93)`.

### Optional fallback key

An operator can still configure a fallback key with `-api-key` (or
`COMMANDCODE_API_KEY`) and choose how it is used with `-api-key-mode`
(or `COMMANDCODE_API_KEY_MODE`):

| Mode | Behavior |
| --- | --- |
| `required` (default) | Every request must bring its own key. A configured key is only used by `/v1/auth/check`. |
| `auto` | Clients with a `user_...` key use it; anything else falls back to the configured key. |
| `server` | Always use the configured key, ignore client keys. |
| `client` | Always use the client key, falling back to the configured key. |

For Docker, put the values in `.env` next to `docker-compose.yml`:

```bash
COMMANDCODE_API_KEY=user_your-commandcode-api-key
COMMANDCODE_API_KEY_MODE=required
```

```bash
docker compose up -d
```

## Request logging

Every request writes **one summary line** to stderr (collected by `docker logs`
or `journalctl`). Timestamps use the configured timezone (`-tz` / `COMMANDCODE_TZ`, default: host zone) with an explicit
offset; colors are enabled only when stderr is a terminal. Errors keep the same
single-line format with level `ERROR`.

```text
2026-12-01T00:35:12+01:00 INFO req=a1b2c3d4 POST /v1/chat/completions model=deepseek/deepseek-v4.1-flash status=200 dur=1.851s ip=203.0.113.10 key=user_… fp=0123abcd len=93
```

| Field | Meaning |
| --- | --- |
| `req=` | Short request ID (chat uses the suffix of `chatcmpl-...` from `usage.jsonl`) |
| `model=` | Mapped model, or `-` for non-chat endpoints |
| `status=` / `dur=` | HTTP status and elapsed time |
| `ip=` | Client IP (forwarded header preferred) |
| `key=` | Masked key: short prefix, stable fingerprint and length — never the full key |

The fingerprint (`fp=`) is a stable hash: compare it across machines to know
whether they are really sending the same key, without exposing it.

Detailed records are opt-in with `-log-verbose`. They keep the historical
`[REQUEST]`, `[AUTH]` and `[UPSTREAM]` prefixes, but print only a safe, masked
set of headers (Authorization, Content-Type, User-Agent, Accept, Traceparent,
B3 and X-Opencode-Session-Id). Query parameters that look like keys are masked,
upstream error bodies are redacted, and bodies are included only with
`-log-bodies` (capped at 4 KB, head and tail, keys masked).

### Log options

| Flag | Env var | Default | Meaning |
| --- | --- | --- | --- |
| `-log-requests` | `COMMANDCODE_LOG_REQUESTS` | `true` | Master switch: one summary line per request; `false` disables summaries and verbose details |
| `-log-verbose` | `COMMANDCODE_LOG_VERBOSE` | `false` | Add masked detailed records (`[REQUEST]`, `[AUTH]`, `[UPSTREAM]`) |
| `-log-bodies` | `COMMANDCODE_LOG_BODIES` | `false` | Include masked bodies in verbose records |
| `-tz` | `COMMANDCODE_TZ` | host zone | IANA zone for timestamps, e.g. `Europe/Madrid`, `America/New_York`, `UTC`, `Local`, or a fixed offset like `+02:00` |

`data/usage.jsonl` is written independently of these flags and is unchanged.

## Troubleshooting a 401

A `401 UNAUTHORIZED` means the key was missing, malformed, or rejected by
CommandCode. The proxy distinguishes both cases:

```text
API key required. Send your own CommandCode API key (it starts with user_)...
Invalid API key user_… (len=17): CommandCode keys start with user_...
```

When CommandCode itself rejects the key, the message names the key that was
sent, so you can compare it with a working machine:

```text
CommandCode rejected the API key sent by the proxy (source: client, key: user_… (len=93))
```

A different prefix or `len` means the key is not really the same: it was
truncated, quoted, wrapped, or replaced. Differences of 1-2 characters are
usually a trailing newline or quote.

On startup the banner shows the active policy:

```text
API key:     per-request only (mode: required) — each client must send its own key
```

To rule out the proxy, call CommandCode directly with the same key:

```bash
curl -s -o /dev/null -w '%{http_code}\n' \
  https://api.commandcode.ai/alpha/generate \
  -H "Authorization: Bearer $COMMANDCODE_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{}'
```

`400` means the key was accepted (the body is invalid on purpose). `401` means
the key itself is invalid or revoked.

## Endpoints

### Health check

```http
GET /health
```

Response:

```json
{"status":"ok"}
```

### List models

```http
GET /v1/models
```

Returns an OpenAI-compatible model list.

### OpenCode config template

```http
GET /opencode-template.jsonc
```

Returns a minimal `opencode.jsonc` config containing only `$schema` and
`providers.commandcode`, with `"apiKey": "user_CHANGEME"`. It contains no
secret, so it is safe to copy or publish. Requests that still use that
placeholder are rejected with an explicit error telling the user to edit
`providers.commandcode.settings.apiKey`.
Override the served file with `COMMANDCODE_OPENCODE_TEMPLATE`.

```bash
curl -fsS https://your-proxy.example.com/opencode-template.jsonc \
  -o ~/.config/opencode/opencode.jsonc
# Then replace user_CHANGEME with your own CommandCode key.
```

### Check the API key

```http
GET /v1/auth/check
```

Tries the key the proxy would use for that request and reports its source,
fingerprint and whether it matches the key configured on the server:

```json
{
  "configured": true,
  "fingerprint": "0123abcd",
  "key": "user_… fp=0123abcd len=93",
  "matches_reference": true,
  "mode": "required",
  "reference_fingerprint": "0123abcd",
  "source": "client",
  "used_for_chat": true,
  "valid": true
}
```

`matches_reference:false` means the client is sending a **different key** than
the one configured on the proxy, even if both are 93 characters long.

Run it from the machine that gets the 401, with the same headers the client
sends. If it says `valid:false`, the key on that machine is the problem.

### Chat completions

```http
POST /v1/chat/completions
```

Example non-streaming request:

```bash
curl http://127.0.0.1:55990/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer your-commandcode-api-key" \
  -d '{
    "model": "deepseek-v4-pro",
    "messages": [
      {"role": "system", "content": "You are helpful."},
      {"role": "user", "content": "Hello"}
    ],
    "stream": false
  }'
```

Example streaming request:

```bash
curl -N http://127.0.0.1:55990/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer your-commandcode-api-key" \
  -d '{
    "model": "deepseek-v4-pro",
    "messages": [
      {"role": "user", "content": "Write a short poem."}
    ],
    "stream": true
  }'
```

## Supported model aliases

The proxy accepts full model IDs and short aliases. Matching ignores case, and
spaces or underscores are treated like dashes, so `DeepSeek V4.1 Flash`,
`deepseek v4.1 flash` and `deepseek-v4.1-flash` all resolve to the same model.

Examples:

| Alias | Maps to |
| --- | --- |
| `deepseek-v4.1-flash`, `deepseek-4.1-flash`, `deepseek-v41-flash` | `deepseek/deepseek-v4.1-flash` |
| `deepseek-v4.1-flash-fast` | `deepseek/deepseek-v4.1-flash-fast` |
| `deepseek-v4-pro`, `deepseek-v4`, `deepseek-pro` | `deepseek/deepseek-v4-pro` |
| `deepseek-v4-flash`, `deepseek-flash` | `deepseek/deepseek-v4-flash` |
| `kimi-k3.1-pro` | `moonshotai/Kimi-K3.1-Pro` |
| `kimi-k3` | `moonshotai/Kimi-K3` |
| `kimi-k2.7-code` | `moonshotai/Kimi-K2.7-Code` |
| `glm-5.3`, `glm5.3` | `zai-org/GLM-5.3` |
| `glm-5.3-flash` | `z-ai/glm-5.3-flash` |
| `minimax-m3` | `MiniMaxAI/MiniMax-M3` |
| `minimax-m3.1-flash` | `minimax/minimax-m3.1-flash` |
| `qwen-3.8-max`, `qwen3.8-max` | `Qwen/Qwen3.8-Max` |
| `qwen-3.8-27b` | `Qwen/Qwen3.8-27B` |
| `step-5-preview`, `step5` | `stepfun/Step-5-Preview` |
| `mimo-v2.6-pro` | `xiaomi/mimo-v2.6-pro` |
| `nemotron-3`, `nemotron3` | `nvidia/nemotron-3-ultra-550b-a55b` |
| `tencent-hy3`, `hy3` | `tencent/hy3-paid` |
| `gpt-6-luna` | `gpt-6-luna` |
| `grok-4.5` | `xai/grok-4.5` |
| `longcat-2.0` | `meituan/LongCat-2.0` |
| `ling-3.1-flash` | `inclusionai/ling-3.1-flash` |
| `mistral-large-4` | `mistral/mistral-large-4` |
| `muse-spark-open` | `meta/muse-spark-open` |
| `inkling`, `inkling-small` | `thinkingmachines/inkling`, `thinkingmachines/inkling-small` |
| `ornith-1.5-122b` | `ornith/ornith-1.5-122b` |

Unknown model names are passed through unchanged. The full alias list lives in
`internal/proxy/model.go`.

`max_tokens` values above 200000 are clamped to 200000 because the upstream API
rejects larger values. `/v1/models` reports that cap as `max_output_tokens` on
every model so clients can size their requests correctly.

## Project structure

```text
.
├── README.md
├── go.mod
├── go.sum
├── main.go
├── bin
│   ├── command-code-proxy
│   └── command-code-proxy.exe
└── internal
    ├── api
    │   ├── commandcode.go
    │   └── openai.go
    ├── proxy
    │   ├── convert.go
    │   ├── model.go
    │   └── proxy.go
    ├── server
    │   └── server.go
    ├── update
    │   └── update.go
    └── version
        └── version.go
```

## How it works

1. Client sends an OpenAI-compatible request to the local proxy.
2. The proxy extracts system messages, maps the model name, and converts messages to CommandCode format.
3. The proxy sends the request to `https://api.commandcode.ai/alpha/generate`.
4. CommandCode streaming NDJSON events are converted back to OpenAI-compatible SSE chunks or collected into a single JSON response.

## Version check

On startup and when running `-version`, the proxy calls:

```text
https://api.github.com/repos/dev2k6/command-code-proxy-server/tags
```

If the latest GitHub tag is newer than the current app version, the version line is displayed as:

```text
v1.0.8 (latest: v1.x.x)
```

## CommandCode version header

The upstream request includes:

```http
x-command-code-version: <latest npm command-code version>
```

The value is fetched from:

```text
https://registry.npmjs.org/command-code/latest
```

The fetched version is cached for 30 minutes. If the registry request fails, the proxy uses the last cached version, or `unknown` if no version has been fetched yet.

## Shareable OpenCode template

`GET /opencode-template.jsonc` returns a **minimal** config containing only
`$schema` and `providers.commandcode`. It never includes MCP servers, agents,
other providers, or real credentials: the API key is replaced with
`user_CHANGEME`. Keep it that way — this endpoint may be reachable
from the internet. If you publish it, set the served file's `baseURL` to the
public proxy address before sharing it.
