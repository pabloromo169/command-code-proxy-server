package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// keyPattern matches CommandCode keys and OpenAI-style placeholders inside free
// text so they can be redacted before logging.
var keyPattern = regexp.MustCompile(`(?:user_|sk-)[A-Za-z0-9_.\-]{8,}`) // FingerprintSecret returns a short, stable hash of a secret. It lets two
// machines compare keys without ever revealing them.
func FingerprintSecret(secret string) string {
	sum := sha256.Sum256([]byte(sanitizeAPIKey(secret)))
	return hex.EncodeToString(sum[:])[:8]
}

// MaskSecret describes a secret safely for logs: a short prefix, a fingerprint
// and its length. The full value is never included.
func MaskSecret(secret string) string {
	clean := sanitizeAPIKey(secret)
	if clean == "" {
		return "empty"
	}
	prefix := clean
	if len(prefix) > 5 {
		prefix = prefix[:5]
	} else {
		prefix = "***"
	}
	return fmt.Sprintf("%s… fp=%s len=%d", prefix, FingerprintSecret(clean), len(clean))
}

// RedactSecrets masks every key-like string found in free text.
func RedactSecrets(text string) string {
	return keyPattern.ReplaceAllStringFunc(text, MaskSecret)
}

// Credential is one place a key was found in a request.
type Credential struct {
	Source string
	Key    string
}

// CredentialSources finds every place a caller may have put an API key:
// headers, query string, cookies and top-level JSON body fields. Seeing which
// source is populated is what tells you why the expected header is empty.
func CredentialSources(r *http.Request, body []byte) []Credential {
	var found []Credential

	headers := []string{
		"Authorization",
		"Proxy-Authorization",
		"X-Api-Key",
		"Api-Key",
		"X-Api-Token",
		"Openai-Api-Key",
		"X-Goog-Api-Key",
	}
	for _, name := range headers {
		if raw := strings.TrimSpace(r.Header.Get(name)); raw != "" {
			found = append(found, Credential{Source: "header:" + name, Key: sanitizeAPIKey(raw)})
		}
	}

	for _, name := range []string{"api_key", "apiKey", "key", "token", "access_token"} {
		if raw := strings.TrimSpace(r.URL.Query().Get(name)); raw != "" {
			found = append(found, Credential{Source: "query:" + name, Key: sanitizeAPIKey(raw)})
		}
	}

	for _, name := range []string{"api_key", "apiKey", "key", "token", "access_token"} {
		if cookie, err := r.Cookie(name); err == nil && cookie.Value != "" {
			found = append(found, Credential{Source: "cookie:" + name, Key: sanitizeAPIKey(cookie.Value)})
		}
	}

	if len(body) > 0 && json.Valid(body) && len(body) <= 1<<20 {
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err == nil {
			for _, name := range []string{"api_key", "apiKey", "key", "token", "access_token"} {
				if value, ok := payload[name].(string); ok && value != "" {
					found = append(found, Credential{Source: "body:" + name, Key: sanitizeAPIKey(value)})
				}
			}
		}
	}

	return found
}
