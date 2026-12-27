# AGENTS.md — CommandCode Proxy Server

OpenAI-compatible proxy (Go). Repo upstream dev2k6/command-code-proxy-server, abandonado en v1.0.7; fork local iterado, version en main.go: v1.0.11. Remoto: pabloromo169/command-code-proxy-server.

## Estructura (1 linea por modulo)
- main.go: flags CLI + env (COMMANDCODE_*), version const, arranca server+update checker.
- internal/proxy/ (nucleo): credenciales y modos de key, conversion OpenAI<->CommandCode, catalogo de modelos (model.go + template.go), logs enmascarados, usage log JSONL.
- internal/api/: tipos de la API upstream de CommandCode (commandcode.go, openai.go).
- internal/server/: HTTP server (server.go): /v1/chat/completions, /chat/completions (alias), /v1/models, /v1/auth/check, /health.
- internal/update/: aviso de nueva version comparando tags de GitHub.
- internal/version/: constante/versionado.

## Comandos (verificados en este repo, via Docker)
- 'go' NO esta en PATH en esta maquina y NO hace falta instalarlo: todo se compila/prueba con la imagen golang:1.26-alpine (ya cacheada; es la misma del Dockerfile multi-stage).
- Check rapido vet+build (verificado 2026-12-25 en esta maquina, exit 0):
  docker run --rm -v "$PWD":/app -w /app golang:1.26-alpine sh -c 'go vet ./... && CGO_ENABLED=0 go build -o /tmp/ccproxy .'
- Arrancar con Docker Compose: docker compose up -d --build  (http://127.0.0.1:55990, volumen ./data:/data)
- Sin Docker solo si Go 1.26.2+ esta instalado: go run main.go ; version: go run main.go -version
- Tests: vet+build+test via Docker y smoke curl /health + /v1/models. No declarar nada "verificado" sin salida real.
- Si un comando Docker falla, reporta la salida tal cual; no pidas instalar Go en el host.

## Reglas de verificacion (metodo poteto, reducido)
- Antes de tocar codigo en tarea no trivial: restatea objetivo y problema en 1-2 frases y espera OK o procede solo si es reversible y barato.
- Prompt util = objetivo + check pasa/falla inequivoco + prueba visible (curl, conteos, build output). Sin el "como", sin teoria inicial.
- Ningun cambio se da por hecho sin salida real del check (build/curl). Prohibido "deberia funcionar".
- Cada bug corregido >=2 veces se convierte en test en internal/<modulo> *_test.go, no en otro texto en este archivo. La prosa que ya no aporte se borra.
- Cambio minimo: prefiere borrar y reutilizar antes que anadir capas. Si el error debe ser imposible, fijalo por tipos/limites (capa 1), no por reglas.

## Notas de despliegue (no ejecutar desde el agente sin pedir)
- scripts/deploy-phone.sh: despliega en el movil ZTE (chroot Debian) via scp/ssh; backup en /opt/ccproxy/ccproxy.bak, rename atomico, verifica /health.
- .github/workflows/release.yml: solo publica release al pushear tag v*; el despliegue es paso local separado.
- No tocar .env ni pegar keys en codigo/README. Las keys en logs van enmascaradas por diseno.