package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/dev2k6/command-code-proxy-server/internal/proxy"
	"github.com/dev2k6/command-code-proxy-server/internal/server"
	"github.com/dev2k6/command-code-proxy-server/internal/update"
)

const appVersion = "v1.0.8"
const repositoryURL = "https://github.com/dev2k6/command-code-proxy-server"
const debugLogging = false

func main() {
	port := flag.String("port", "", "Port to run the server on (default: 55990)")
	host := flag.String("host", "", "Host to bind to (default: 127.0.0.1)")
	apiKey := flag.String("api-key", "", "Optional fallback CommandCode API key (requires -api-key-mode auto, server or client)")
	apiKeyMode := flag.String("api-key-mode", "required", "Which API key to use: required, auto, server or client")
	logRequests := flag.Bool("log-requests", true, "Log every request (headers, query, body size, credential sources) with keys masked")
	logBodies := flag.Bool("log-bodies", false, "Log request bodies too (keys are masked)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *apiKey == "" {
		*apiKey = os.Getenv("COMMANDCODE_API_KEY")
	}
	if mode := os.Getenv("COMMANDCODE_API_KEY_MODE"); mode != "" && *apiKeyMode == "required" {
		*apiKeyMode = mode
	}
	if v := os.Getenv("COMMANDCODE_LOG_REQUESTS"); v != "" {
		*logRequests = v != "0" && strings.ToLower(v) != "false"
	}
	if v := os.Getenv("COMMANDCODE_LOG_BODIES"); v != "" {
		*logBodies = v != "0" && strings.ToLower(v) != "false"
	}

	if *showVersion {
		fmt.Println(versionText())
		return
	}

	p := proxy.NewProxy(*apiKey)
	p.APIKeyMode = proxy.NormalizeAPIKeyMode(*apiKeyMode)
	p.LogRequests = *logRequests
	p.LogBodies = *logBodies
	p.Debug = debugLogging

	srv := server.NewServer(p)
	srv.SetPort(*port)
	srv.SetHost(*host)

	printStartupInfo(srv)

	srv.Start()
}

func versionText() string {
	latest, hasUpdate, err := update.LatestVersion(appVersion)
	if err != nil || !hasUpdate {
		return appVersion
	}
	return fmt.Sprintf("%s (latest: %s)", appVersion, latest)
}

func printStartupInfo(srv *server.Server) {
	fmt.Println("")
	fmt.Println("========================================")
	fmt.Println("  CommandCode Proxy Server")
	fmt.Println("========================================")
	fmt.Println("")
	fmt.Printf("  Version:     %s\n", versionText())
	fmt.Printf("  Repository:  %s\n", repositoryURL)
	fmt.Printf("  Host:        %s\n", srv.GetHost())
	fmt.Printf("  Port:        %s\n", srv.GetPort())
	fmt.Printf("  API key:     %s\n", describeAPIKey(srv.Proxy))
	fmt.Printf("  Request log: %s\n", describeRequestLog(srv.Proxy))
	fmt.Println("  Base URL:    https://api.commandcode.ai")
	fmt.Println("")
	fmt.Println("  Endpoints:")
	fmt.Println("    POST /v1/chat/completions  (OpenAI-compatible)")
	fmt.Println("    POST /chat/completions     (OpenAI-compatible alias)")
	fmt.Println("    POST /v1/responses         (OpenAI Responses-compatible)")
	fmt.Println("    GET  /v1/models            (list models)")
	fmt.Println("    GET  /v1/auth/check        (check the API key)")
	fmt.Println("    GET  /health               (health check)")
	fmt.Println("")
	fmt.Printf("  Server running on http://%s:%s\n", srv.GetHost(), srv.GetPort())
	fmt.Println("")
	fmt.Println("  Press Ctrl+C to stop")
	fmt.Println("========================================")
}

func describeAPIKey(p *proxy.Proxy) string {
	if p.APIKeyMode == proxy.APIKeyModeRequired {
		if p.APIKey == "" {
			return "per-request only (mode: required) — each client must send its own key"
		}
		return "per-request only (mode: required) — the configured key is used only by /v1/auth/check"
	}
	if p.APIKey == "" {
		return fmt.Sprintf("none (mode: %s, only client keys are used)", p.APIKeyMode)
	}
	fingerprint := p.APIKey
	if len(fingerprint) > 5 {
		fingerprint = fingerprint[:5] + "…"
	}
	return fmt.Sprintf("configured %s (mode: %s)", fingerprint, p.APIKeyMode)
}

func describeRequestLog(p *proxy.Proxy) string {
	switch {
	case !p.LogRequests:
		return "off"
	case p.LogBodies:
		return "on (headers + masked bodies)"
	default:
		return "on (headers + credential sources, bodies off)"
	}
}
