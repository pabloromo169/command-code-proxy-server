package update

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func withTagsURL(t *testing.T, url string) {
	t.Helper()
	old := tagsURL
	tagsURL = url
	t.Cleanup(func() { tagsURL = old })
}

func tagsServer(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
}

func TestLatestVersion(t *testing.T) {
	cases := []struct {
		name       string
		current    string
		body       string
		wantLatest string
		wantUpdate bool
		wantErr    bool
	}{
		{"hay mas nuevo", "v1.0.11", `[{"name":"v1.0.9"},{"name":"v1.0.12"}]`, "v1.0.12", true, false},
		{"al dia", "v1.0.11", `[{"name":"v1.0.11"}]`, "v1.0.11", false, false},
		{"sin tags", "v1.0.11", `[]`, "", false, false},
		{"solo nombres vacios", "v1.0.11", `[{"name":""}]`, "", false, false},
		{"tag no numerico mayor se descarta", "v1.0.11", `[{"name":"v9999.x"},{"name":"v1.0.12"}]`, "v1.0.12", true, false},
		{"solo tags no numericos", "v1.0.11", `[{"name":"nightly"},{"name":"v9999.x"}]`, "", false, false},
		{"v1.2 valido de dos componentes", "v1.1.0", `[{"name":"v1.2"}]`, "v1.2", true, false},
		{"cuarto componente no afecta", "v1.0.11", `[{"name":"v1.0.11.4"}]`, "v1.0.11.4", false, false},
		{"sufijo en tercer componente se descarta", "v1.0.11", `[{"name":"v9.9.9-beta"},{"name":"v1.0.11"}]`, "v1.0.11", false, false},
		{"json invalido es error", "v1.0.11", `not json`, "", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := tagsServer(tc.body)
			defer srv.Close()
			withTagsURL(t, srv.URL)
			latest, hasUpdate, err := LatestVersion(tc.current)
			if tc.wantErr && err == nil {
				t.Fatal("want err != nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if latest != tc.wantLatest || hasUpdate != tc.wantUpdate {
				t.Fatalf("got (%q,%v), want (%q,%v)", latest, hasUpdate, tc.wantLatest, tc.wantUpdate)
			}
		})
	}
}

func TestLatestVersionHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	withTagsURL(t, srv.URL)
	latest, hasUpdate, err := LatestVersion("v1.0.11")
	if err == nil {
		t.Fatal("403 debio ser error")
	}
	if latest != "" || hasUpdate {
		t.Fatalf("en error se esperaba (\"\",false), got (%q,%v)", latest, hasUpdate)
	}
}

func TestParseAndCompareVersion(t *testing.T) {
	parseCases := []struct {
		in   string
		want [3]int
	}{
		{"v1.2.3", [3]int{1, 2, 3}},
		{"V2.0.0", [3]int{2, 0, 0}},
		{"1.2", [3]int{1, 2, 0}},
		{"v1.0.11.4", [3]int{1, 0, 11}},
		{"v1.0.x", [3]int{1, 0, 0}},
		{"nightly", [3]int{0, 0, 0}},
		{"", [3]int{0, 0, 0}},
	}
	for _, tc := range parseCases {
		if got := parseVersion(tc.in); got != tc.want {
			t.Errorf("parseVersion(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	cmpCases := []struct {
		a, b string
		want int
	}{
		{"v1.0.12", "v1.0.11", 1},
		{"v1.0.11", "v1.0.11", 0},
		{"v1.0.9", "v1.0.11", -1},
		{"1.2", "1.2.0", 0},
	}
	for _, tc := range cmpCases {
		if got := compareVersion(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersion(%q,%q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
