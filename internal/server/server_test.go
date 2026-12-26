package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dev2k6/command-code-proxy-server/internal/proxy"
)

func TestHealthAndModels(t *testing.T) {
	h := NewServer(proxy.NewProxy("")).Handler

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /health: got %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); got != `{"status":"ok"}` {
		t.Fatalf("GET /health body: got %q, want {\"status\":\"ok\"}", got)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/models: got %d, want 200", rec.Code)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("GET /v1/models: invalid JSON: %v", err)
	}
	if len(list.Data) == 0 {
		t.Fatal("GET /v1/models: empty model list")
	}
	found := false
	for _, m := range list.Data {
		if m.ID == "deepseek/deepseek-v4.1-flash" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("GET /v1/models: deepseek/deepseek-v4.1-flash not present")
	}
}

func TestSettersAndDefaults(t *testing.T) {
	s := NewServer(proxy.NewProxy(""))
	if s.GetHost() != "127.0.0.1" || s.GetPort() != "55990" {
		t.Fatalf("defaults: got %s:%s", s.GetHost(), s.GetPort())
	}
	s.SetPort("")
	s.SetHost("")
	if s.GetHost() != "127.0.0.1" || s.GetPort() != "55990" {
		t.Fatalf("setters vacios deben ignorarse: got %s:%s", s.GetHost(), s.GetPort())
	}
	s.SetPort("8080")
	s.SetHost("0.0.0.0")
	if s.GetHost() != "0.0.0.0" || s.GetPort() != "8080" {
		t.Fatalf("setters: got %s:%s", s.GetHost(), s.GetPort())
	}
}

func TestRoutingAndRequestIP(t *testing.T) {
	h := NewServer(proxy.NewProxy("")).Handler
	// Ruta desconocida -> 404 del mux.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/no-existe", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ruta desconocida: got %d, want 404", rec.Code)
	}
	// Alias sin clave -> 401 igual que /v1/chat/completions (mismo handler).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("alias /chat/completions: got %d, want 401; body=%s", rec.Code, rec.Body.String())
	}
	// requestIP: precedencia XFF > X-Real-Ip > RemoteAddr.
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.RemoteAddr = "192.0.2.1:5555"
	r.Header.Set("X-Forwarded-For", " 203.0.113.7 , 70.0.0.1")
	r.Header.Set("X-Real-Ip", "198.51.100.9")
	if got := requestIP(r); got != "203.0.113.7" {
		t.Fatalf("XFF debe ganar recortado: got %q", got)
	}
	r2 := httptest.NewRequest(http.MethodGet, "/health", nil)
	r2.RemoteAddr = "192.0.2.1:5555"
	r2.Header.Set("X-Real-Ip", "198.51.100.9")
	if got := requestIP(r2); got != "198.51.100.9" {
		t.Fatalf("X-Real-Ip: got %q", got)
	}
	r3 := httptest.NewRequest(http.MethodGet, "/health", nil)
	r3.RemoteAddr = "192.0.2.1:5555"
	if got := requestIP(r3); got != "192.0.2.1" {
		t.Fatalf("RemoteAddr: got %q", got)
	}
}

func TestStatusRecorderImplicit200(t *testing.T) {
	rec := &statusRecorder{ResponseWriter: httptest.NewRecorder()}
	if _, err := rec.Write([]byte("hola")); err != nil {
		t.Fatal(err)
	}
	if rec.status != http.StatusOK {
		t.Fatalf("Write sin WriteHeader debe ser 200: got %d", rec.status)
	}
	rec2 := &statusRecorder{ResponseWriter: httptest.NewRecorder()}
	rec2.WriteHeader(http.StatusTeapot)
	if rec2.status != http.StatusTeapot {
		t.Fatalf("WriteHeader explicito: got %d", rec2.status)
	}
}
