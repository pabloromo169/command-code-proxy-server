package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/dev2k6/command-code-proxy-server/internal/proxy"
	"github.com/dev2k6/command-code-proxy-server/internal/server"
	"github.com/dev2k6/command-code-proxy-server/internal/update"
)

const appVersion = "v1.0.11"
const repositoryURL = "https://github.com/pabloromo169/command-code-proxy-server"
const debugLogging = false

func main() {
	port := flag.String("port", "", "Port to run the server on (default: 55990)")
	host := flag.String("host", "", "Host to bind to (default: 127.0.0.1)")
	apiKey := flag.String("api-key", "", "Optional fallback CommandCode API key (requires -api-key-mode auto, server or client)")
	apiKeyMode := flag.String("api-key-mode", "required", "Which API key to use: required, auto, server or client")
	logRequests := flag.Bool("log-requests", true, "Log one summary line per request with keys masked")
	logVerbose := flag.Bool("log-verbose", false, "Also log detailed request records (headers, query, credential sources, upstream calls) with keys masked")
	logBodies := flag.Bool("log-bodies", false, "Include masked bodies in verbose logs")
	timezone := flag.String("tz", "", "IANA timezone for log timestamps, e.g. Europe/Madrid or America/New_York (default: host local zone)")
	usageLog := flag.String("usage-log", "", "Path to append JSONL usage records for chat requests (optional)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	explicit := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	*apiKey = resolvePrecedence(explicit["api-key"], *apiKey, os.Getenv("COMMANDCODE_API_KEY"))
	*apiKeyMode = resolvePrecedence(explicit["api-key-mode"], *apiKeyMode, os.Getenv("COMMANDCODE_API_KEY_MODE"))
	*logRequests = resolveBoolPrecedence(explicit["log-requests"], *logRequests, os.Getenv("COMMANDCODE_LOG_REQUESTS"))
	*logVerbose = resolveBoolPrecedence(explicit["log-verbose"], *logVerbose, os.Getenv("COMMANDCODE_LOG_VERBOSE"))
	*logBodies = resolveBoolPrecedence(explicit["log-bodies"], *logBodies, os.Getenv("COMMANDCODE_LOG_BODIES"))
	*timezone = resolvePrecedence(explicit["tz"], *timezone, os.Getenv("COMMANDCODE_TZ"))
	*usageLog = resolvePrecedence(explicit["usage-log"], *usageLog, os.Getenv("COMMANDCODE_USAGE_LOG"))

	if *showVersion {
		fmt.Println(versionText())
		return
	}

	p := proxy.NewProxy(*apiKey)
	p.APIKeyMode = proxy.NormalizeAPIKeyMode(*apiKeyMode)
	p.LogRequests = *logRequests
	p.Verbose = *logVerbose
	p.LogBodies = *logBodies
	proxy.SetLogTimezone(*timezone)
	p.Debug = debugLogging
	if *usageLog != "" {
		ul, err := proxy.NewUsageLogger(*usageLog)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to open usage log %s: %v\n", *usageLog, err)
			os.Exit(1)
		}
		p.Usage = ul
		defer ul.Close()
	}

	srv := server.NewServer(p)
	srv.SetPort(*port)
	srv.SetHost(*host)

	printStartupInfo(srv, *usageLog)

	if err := srv.Start(); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}

// resolvePrecedence applies the uniform flag > env > default rule for
// string options: an explicit flag wins, otherwise a non-empty env fills
// the default, otherwise the flag value (the default) stands.
func resolvePrecedence(explicit bool, flagVal, envVal string) string {
	if explicit || envVal == "" {
		return flagVal
	}
	return envVal
}

// resolveBoolPrecedence is resolvePrecedence for booleans, keeping the
// existing env parsing: only "0" and "false" (case-insensitive) are false.
func resolveBoolPrecedence(explicit bool, flagVal bool, envVal string) bool {
	if explicit || envVal == "" {
		return flagVal
	}
	return envVal != "0" && strings.ToLower(envVal) != "false"
}

func versionText() string {
	latest, hasUpdate, err := update.LatestVersion(appVersion)
	if err != nil || !hasUpdate {
		return appVersion
	}
	return fmt.Sprintf("%s (latest: %s)", appVersion, latest)
}

func printStartupInfo(srv *server.Server, usageLogPath string) {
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
	if usageLogPath != "" {
		fmt.Printf("  Usage log:   %s\n", usageLogPath)
	} else {
		fmt.Println("  Usage log:   off")
	}
	fmt.Println("  Base URL:    https://api.commandcode.ai")
	fmt.Println("")
	fmt.Println("  Endpoints:")
	fmt.Println("    POST /v1/chat/completions       (OpenAI-compatible)")
	fmt.Println("    POST /chat/completions          (OpenAI-compatible alias)")
	fmt.Println("    POST /v1/responses              (OpenAI Responses-compatible)")
	fmt.Println("    GET  /v1/models                 (list models)")
	fmt.Println("    GET  /v1/auth/check             (check the API key)")
	fmt.Println("    GET  /health                    (health check)")
	fmt.Println("    GET  /opencode-template.jsonc   (shareable OpenCode config)")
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
	case p.Verbose && p.LogBodies:
		return "one line/request + verbose (safe headers + masked bodies)"
	case p.Verbose:
		return "one line/request + verbose (safe headers, bodies off)"
	default:
		return "one line/request (verbose off)"
	}
}
