package proxy

import (
	"net/http"
	"os"
	"regexp"
)

const (
	defaultTemplatePath = "/data/opencode.template.jsonc"
	localTemplatePath   = "data/opencode.template.jsonc"
)

// Never serve a real key from the template, even if someone drops one in.
var templateAPIKeyPattern = regexp.MustCompile(`("apiKey"\s*:\s*")[^"]*(")`)

func openCodeTemplatePath() string {
	if path := os.Getenv("COMMANDCODE_OPENCODE_TEMPLATE"); path != "" {
		return path
	}
	if _, err := os.Stat(defaultTemplatePath); err == nil {
		return defaultTemplatePath
	}
	return localTemplatePath
}

// HandleOpenCodeTemplate serves the shareable OpenCode config template. The
// generated file contains only the placeholder key, so it is safe to expose.
func (p *Proxy) HandleOpenCodeTemplate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := os.ReadFile(openCodeTemplatePath())
	if err != nil {
		http.Error(w, "template not available", http.StatusNotFound)
		return
	}
	// Defense in depth: force the placeholder even if the file was edited by hand.
	data = templateAPIKeyPattern.ReplaceAll(data, []byte("${1}"+PlaceholderAPIKey+"${2}"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
