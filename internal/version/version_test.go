package version

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func resetCache(t *testing.T) {
	t.Helper()
	oldURL := registryURL
	oldClient := httpClient
	versionMu.Lock()
	versionInfo = nil
	versionMu.Unlock()
	t.Cleanup(func() {
		registryURL = oldURL
		httpClient = oldClient
		versionMu.Lock()
		versionInfo = nil
		versionMu.Unlock()
	})
}

func TestGetCommandCodeVersion(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		primeAge time.Duration // 0 = sin caché; >0 = caché con esa antigüedad
		primeVal string
		want     string
	}{
		{
			name: "fetch ok sin cache", status: 200, body: `{"version":"9.9.9"}`, want: "9.9.9",
		},
		{
			name: "cache fresca evita red", status: 500, body: "boom", primeAge: time.Minute, primeVal: "1.2.3", want: "1.2.3",
		},
		{
			name: "http error sin cache es unknown", status: 500, body: "boom", want: "unknown",
		},
		{
			name: "http error con cache caducada devuelve vieja", status: 503, body: "down", primeAge: 2 * time.Hour, primeVal: "0.9.0", want: "0.9.0",
		},
		{
			name: "json sin version es unknown", status: 200, body: `{"name":"command-code"}`, want: "unknown",
		},
		{
			name: "version no string es unknown", status: 200, body: `{"version":42}`, want: "unknown",
		},
		{
			name: "json roto es unknown", status: 200, body: `not json`, want: "unknown",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetCache(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)
			registryURL = srv.URL
			if tc.primeAge > 0 {
				versionMu.Lock()
				versionInfo = &VersionInfo{Version: tc.primeVal, LastUpdated: time.Now().Add(-tc.primeAge)}
				versionMu.Unlock()
			}
			if got := GetCommandCodeVersion(); got != tc.want {
				t.Fatalf("GetCommandCodeVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFetchTimeoutIsBounded(t *testing.T) {
	resetCache(t)
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release // servidor lento: nunca responde hasta que el test lo libera
		_, _ = w.Write([]byte(`{"version":"9.9.9"}`))
	}))
	t.Cleanup(func() { once.Do(func() { close(release) }); srv.Close() })
	registryURL = srv.URL
	httpClient = &http.Client{Timeout: 50 * time.Millisecond}
	start := time.Now()
	got := GetCommandCodeVersion()
	elapsed := time.Since(start)
	once.Do(func() { close(release) })
	if got != "unknown" {
		t.Fatalf("timeout sin cache = %q, want unknown", got)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("fetch no acotado por timeout: tardo %v", elapsed)
	}
}
