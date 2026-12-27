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
	if appVersion != "v1.0.14" {
		t.Fatalf("appVersion = %q, want v1.0.14 (spec main.md)", appVersion)
	}
	if repositoryURL != "https://github.com/pabloromo169/command-code-proxy-server" {
		t.Fatalf("repositoryURL debe apuntar al fork: %q", repositoryURL)
	}
}

func TestResolvePrecedence(t *testing.T) {
	cases := []struct {
		name            string
		explicit        bool
		flagVal, envVal string
		want            string
	}{
		{"flag explicito required gana a env server", true, "required", "server", "required"},
		{"env rellena el default sin flag", false, "required", "server", "server"},
		{"sin flag ni env queda el default", false, "required", "", "required"},
		{"flag explicito vacio gana a env", true, "", "user_env", ""},
		{"env rellena vacio sin flag", false, "", "user_env", "user_env"},
		{"sin nada queda vacio", false, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolvePrecedence(tc.explicit, tc.flagVal, tc.envVal); got != tc.want {
				t.Fatalf("resolvePrecedence(%v,%q,%q) = %q, want %q", tc.explicit, tc.flagVal, tc.envVal, got, tc.want)
			}
		})
	}
}

func TestResolveBoolPrecedence(t *testing.T) {
	cases := []struct {
		name     string
		explicit bool
		flagVal  bool
		envVal   string
		want     bool
	}{
		{"-log-verbose gana a env false", true, true, "false", true},
		{"flag false explicito gana a env true", true, false, "1", false},
		{"env rellena sin flag (false)", false, false, "false", false},
		{"env rellena sin flag (0)", false, true, "0", false},
		{"env rellena sin flag (yes=true)", false, false, "yes", true},
		{"sin flag ni env queda el default", false, true, "", true},
		{"env FALSE en mayusculas es false", false, true, "FALSE", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveBoolPrecedence(tc.explicit, tc.flagVal, tc.envVal); got != tc.want {
				t.Fatalf("resolveBoolPrecedence(%v,%v,%q) = %v, want %v", tc.explicit, tc.flagVal, tc.envVal, got, tc.want)
			}
		})
	}
}
