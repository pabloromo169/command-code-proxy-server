package main

import (
	"strings"
	"testing"

	"github.com/dev2k6/command-code-proxy-server/internal/proxy"
)

func TestDescribeAPIKey(t *testing.T) {
	cases := []struct {
		name string
		p    *proxy.Proxy
		want string
	}{
		{"required sin clave", &proxy.Proxy{APIKeyMode: proxy.APIKeyModeRequired}, "per-request only (mode: required) — each client must send its own key"},
		{"required con clave", &proxy.Proxy{APIKeyMode: proxy.APIKeyModeRequired, APIKey: "user_supersecret"}, "per-request only (mode: required) — the configured key is used only by /v1/auth/check"},
		{"auto sin clave", &proxy.Proxy{APIKeyMode: proxy.APIKeyModeAuto}, "none (mode: auto, only client keys are used)"},
		{"auto con clave no filtra", &proxy.Proxy{APIKeyMode: proxy.APIKeyModeAuto, APIKey: "user_supersecret"}, "configured user_… (mode: auto)"},
		{"server con clave corta", &proxy.Proxy{APIKeyMode: proxy.APIKeyModeServer, APIKey: "abc"}, "configured abc (mode: server)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := describeAPIKey(tc.p)
			if got != tc.want {
				t.Fatalf("describeAPIKey = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "supersecret") {
				t.Fatalf("filtra la clave: %q", got)
			}
		})
	}
}

func TestDescribeRequestLog(t *testing.T) {
	cases := []struct {
		name                    string
		logReq, verbose, bodies bool
		want                    string
	}{
		{"off", false, true, true, "off"},
		{"solo resumen", true, false, false, "one line/request (verbose off)"},
		{"verbose sin bodies", true, true, false, "one line/request + verbose (safe headers, bodies off)"},
		{"verbose con bodies", true, true, true, "one line/request + verbose (safe headers + masked bodies)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &proxy.Proxy{LogRequests: tc.logReq, Verbose: tc.verbose, LogBodies: tc.bodies}
			if got := describeRequestLog(p); got != tc.want {
				t.Fatalf("describeRequestLog = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAppVersionConstant(t *testing.T) {
	if appVersion != "v1.0.11" {
		t.Fatalf("appVersion = %q, want v1.0.11 (spec main.md)", appVersion)
	}
	if !strings.HasPrefix(repositoryURL, "https://github.com/") {
		t.Fatalf("repositoryURL inesperada: %q", repositoryURL)
	}
}
