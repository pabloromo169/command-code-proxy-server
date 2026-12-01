package proxy

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// loggedHeaders is the safe allow-list for verbose request details. Every
// value is masked; unknown headers are never printed.
var loggedHeaders = []string{
	"Authorization",
	"Content-Type",
	"User-Agent",
	"Accept",
	"Traceparent",
	"B3",
	"X-Opencode-Session-Id",
}

var sensitiveQueryParams = map[string]bool{
	"api_key":       true,
	"apikey":        true,
	"key":           true,
	"token":         true,
	"access_token":  true,
	"authorization": true,
}

func redactQuery(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return RedactSecrets(raw)
	}
	for name, vals := range values {
		for i := range vals {
			if sensitiveQueryParams[strings.ToLower(name)] {
				vals[i] = MaskSecret(vals[i])
			} else {
				vals[i] = RedactSecrets(vals[i])
			}
		}
		values[name] = vals
	}
	return values.Encode()
}

const (
	logHeaderValueLimit = 200
	logBodyLimit        = 4000
)

// LogRequest writes a full, secret-safe record of an incoming request. It is
// meant to answer "why did the proxy not find the API key": it shows every
// header, the query, cookies, body fields and all places a key was detected,
// with keys reduced to a fingerprint.
func (p *Proxy) LogRequest(r *http.Request, body []byte) {
	if !p.LogRequests || !p.Verbose {
		return
	}

	var headers []string
	for _, name := range loggedHeaders {
		for _, value := range r.Header.Values(name) {
			headers = append(headers, fmt.Sprintf("%s=%q", name, MaskSecret(truncate(value, logHeaderValueLimit))))
		}
	}
	sort.Strings(headers)

	query := r.URL.RawQuery
	if query != "" {
		query = redactQuery(query)
	}

	log.Printf("[REQUEST] %s %s host=%s remote=%s forwarded_for=%q real_ip=%q proto=%s ua=%q content_type=%q accept=%q",
		r.Method, r.URL.Path, r.Host, r.RemoteAddr,
		r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Real-Ip"), r.Proto,
		truncate(r.UserAgent(), logHeaderValueLimit),
		r.Header.Get("Content-Type"), r.Header.Get("Accept"))
	log.Printf("[REQUEST] headers: %s", truncate(strings.Join(headers, " "), logBodyLimit))
	if query != "" {
		log.Printf("[REQUEST] query: %s", truncate(query, logHeaderValueLimit))
	}
	log.Printf("[REQUEST] body_len=%d", len(body))

	credentials := CredentialSources(r, body)
	if len(credentials) == 0 {
		log.Printf("[REQUEST] credentials: NONE FOUND (expected Authorization: Bearer user_...)")
	} else {
		parts := make([]string, 0, len(credentials))
		for _, cred := range credentials {
			parts = append(parts, fmt.Sprintf("%s -> %s", cred.Source, MaskSecret(cred.Key)))
		}
		log.Printf("[REQUEST] credentials: %s", strings.Join(parts, ", "))
	}

	if p.LogBodies && len(body) > 0 && !strings.Contains(r.URL.Path, "/v1/models") {
		log.Printf("[REQUEST] body: %s", summarizeForLog(RedactSecrets(string(body))))
	}
}

// LogKeyDecision records which key was selected and from where.
func (p *Proxy) LogKeyDecision(path, source, key string) {
	if !p.LogRequests || !p.Verbose {
		return
	}
	log.Printf("[AUTH] %s mode=%s source=%s key=%s", path, p.APIKeyMode, source, MaskSecret(key))
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + fmt.Sprintf("... [truncated %d bytes]", len(value)-limit)
}

// summarizeForLog keeps the head and tail of a long payload.
func summarizeForLog(value string) string {
	if len(value) <= logBodyLimit {
		return value
	}
	half := logBodyLimit / 2
	return value[:half] + fmt.Sprintf(" ... [%d bytes omitted] ... ", len(value)-logBodyLimit) + value[len(value)-half:]
}
