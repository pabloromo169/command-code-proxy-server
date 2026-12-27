package proxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dev2k6/command-code-proxy-server/internal/api"
	"github.com/dev2k6/command-code-proxy-server/internal/version"
	"github.com/google/uuid"
)

const defaultBaseURL = "https://api.commandcode.ai"
const defaultTimeout = 300 * time.Second
const debugLogLimit = 20000
const commandCodeKeyPrefix = "user_"

// maxRequestBodySize protects the proxy from oversized uploads.
const maxRequestBodySize = 64 << 20

// MaxOutputTokens is the largest max_tokens value CommandCode accepts.
const MaxOutputTokens = 200000

// PlaceholderAPIKey is the value shipped in the shareable OpenCode template.
// Requests using it are rejected with an explicit, actionable error.
const PlaceholderAPIKey = "user_CHANGEME"

const placeholderKeyMessage = "Has copiado la plantilla sin cambiar la clave: edita providers.commandcode.settings.apiKey en tu opencode.jsonc y sustituye " + PlaceholderAPIKey + " por tu clave de CommandCode (user_...)."

// API key resolution modes.
const (
	APIKeyModeAuto     = "auto"
	APIKeyModeServer   = "server"
	APIKeyModeClient   = "client"
	APIKeyModeRequired = "required"
)

func truncateLog(s string) string {
	if len(s) <= debugLogLimit {
		return s
	}
	return s[:debugLogLimit] + fmt.Sprintf("... [truncated %d bytes]", len(s)-debugLogLimit)
}

func (p *Proxy) debugf(format string, args ...any) {
	if p.Debug {
		log.Printf(format, args...)
	}
}

func (p *Proxy) writeOpenAIError(w http.ResponseWriter, status int, message, errType string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.OpenAIErrorResponse{Error: api.OpenAIError{
		Message: message,
		Type:    errType,
		Param:   nil,
		Code:    nil,
	}})
}

var retryAfterPattern = regexp.MustCompile(`(?i)retry after\s+(\d+)\s*s`)

// classifyUpstreamError maps a non-200 upstream response to the client
// status, error type and optional Retry-After seconds. Rate-limit and
// quota signals in the message win over the bare status code; everything
// else keeps the current mapping (5xx -> 502, other 4xx passthrough).
func classifyUpstreamError(status int, safeBody string) (clientStatus int, errType string, retryAfter int) {
	if status == http.StatusUnauthorized {
		return status, "api_error", 0
	}
	lower := strings.ToLower(safeBody)
	if strings.Contains(lower, "exceeded your current quota") || strings.Contains(lower, "insufficient_quota") {
		return http.StatusTooManyRequests, "insufficient_quota", 0
	}
	if strings.Contains(lower, "rate limit") || strings.Contains(lower, "rate_limit") || strings.Contains(lower, "retry after") {
		return http.StatusTooManyRequests, "rate_limit_error", parseRetryAfter(safeBody)
	}
	clientStatus = http.StatusBadGateway
	if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
		clientStatus = status
	}
	return clientStatus, "api_error", 0
}

func parseRetryAfter(text string) int {
	m := retryAfterPattern.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

func normalizeFinishReason(reason string) string {
	switch reason {
	case "tool_calls", "tool-calls":
		return "tool_calls"
	case "length", "max_tokens":
		return "length"
	case "content_filter", "content-filter":
		return "content_filter"
	default:
		return "stop"
	}
}

// Proxy struct
type Proxy struct {
	APIKey      string
	APIKeyMode  string
	BaseURL     string
	Client      *http.Client
	Debug       bool
	LogRequests bool
	Verbose     bool
	LogBodies   bool
	Usage       *UsageLogger
}

// NewProxy creates a new proxy instance
func NewProxy(apiKey string) *Proxy {
	return &Proxy{
		APIKey:     sanitizeAPIKey(apiKey),
		APIKeyMode: NormalizeAPIKeyMode(""),
		BaseURL:    defaultBaseURL,
		Client:     &http.Client{Timeout: defaultTimeout},
	}
}

// BuildRequest builds the CommandCode request body
func (p *Proxy) BuildRequest(openAIReq api.OpenAIChatRequest) (api.CCRequestBody, error) {
	model := MapModel(openAIReq.Model)
	system, msgs := ExtractSystem(openAIReq.Messages)
	ccMessages := ConvertMessages(msgs)

	temperature := 0.3
	maxTokens := 64000
	if openAIReq.Temperature != nil {
		temperature = *openAIReq.Temperature
	}
	if openAIReq.MaxTokens != nil {
		maxTokens = *openAIReq.MaxTokens
	}
	if openAIReq.MaxCompletionTokens != nil {
		maxTokens = *openAIReq.MaxCompletionTokens
	}
	// CommandCode rejects params.max_tokens above MaxOutputTokens.
	if maxTokens > MaxOutputTokens {
		maxTokens = MaxOutputTokens
	}
	if maxTokens <= 0 {
		maxTokens = 64000
	}

	tools := ConvertTools(openAIReq.Tools)

	ccBody := api.CCRequestBody{
		Config: api.CCConfig{
			WorkingDir:    ".",
			Date:          time.Now().Format("2006-01-02"),
			Environment:   "cli",
			Structure:     []string{},
			IsGitRepo:     false,
			CurrentBranch: "",
			MainBranch:    "main",
			GitStatus:     "",
			RecentCommits: []string{},
		},
		Memory: "",
		Taste:  "",
		Skills: "",
		Params: api.CCChatParams{
			Model:       model,
			Messages:    ccMessages,
			Tools:       tools,
			System:      system,
			MaxTokens:   maxTokens,
			Temperature: temperature,
			Stream:      true,
		},
		ThreadID: uuid.New().String(),
	}

	return ccBody, nil
}

// setCLIHeaders makes an upstream request look like the official Command Code
// CLI. Command Code gates /alpha/generate on the client identity: without
// `User-Agent: cli` it returns 403 FORBIDDEN ("This method is not allowed. The
// $1 Go plan can only be used in the Command Code harness"), even when the key
// and plan are valid. The remaining x-* headers are the CLI's attribution and
// session metadata (session id must match the body's threadId so cached turns
// are billed as cache reads).
func setCLIHeaders(req *http.Request, threadID string) {
	req.Header.Set("User-Agent", "cli")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-command-code-version", version.GetCommandCodeVersion())
	req.Header.Set("x-cli-environment", "production")
	req.Header.Set("x-cli-surface", "cli")
	req.Header.Set("x-taste-learning", "false")
	if threadID != "" {
		req.Header.Set("x-session-id", threadID)
	}
}

// CreateUpstreamRequest creates a new HTTP request to the CommandCode API
func (p *Proxy) CreateUpstreamRequest(ctx context.Context, ccBody api.CCRequestBody, apiKey string) (*http.Request, error) {
	reqJSON, err := json.Marshal(ccBody)
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", err)
	}

	p.debugf("[DEBUG] CommandCode request body: %s", truncateLog(string(reqJSON)))

	ccReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.BaseURL+"/alpha/generate", bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("failed to create upstream request: %w", err)
	}

	setCLIHeaders(ccReq, ccBody.ThreadID)
	ccReq.Header.Set("Authorization", "Bearer "+apiKey)
	ccReq.Header.Set("Accept", "text/event-stream")

	if p.LogRequests && p.Verbose {
		log.Printf("[UPSTREAM] POST %s model=%q auth=%s version=%q body_len=%d",
			p.BaseURL+"/alpha/generate", ccBody.Params.Model, MaskSecret(apiKey),
			ccReq.Header.Get("x-command-code-version"), len(reqJSON))
		if p.LogBodies {
			log.Printf("[UPSTREAM] body: %s", summarizeForLog(RedactSecrets(string(reqJSON))))
		}
	}

	return ccReq, nil
}

// CallUpstream makes the request to CommandCode API
func (p *Proxy) CallUpstream(req *http.Request) (*http.Response, error) {
	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upstream error: %w", err)
	}
	return resp, nil
}

// CheckAPIKey verifies a key against CommandCode without spending credits.
// It sends a well-formed request for a non-existent model: the upstream checks
// auth before resolving the model, so 401 means the key is bad and any other
// status means it was accepted.
func (p *Proxy) CheckAPIKey(ctx context.Context, apiKey string) error {
	probe := api.CCRequestBody{
		Config: api.CCConfig{
			WorkingDir:    ".",
			Environment:   "cli",
			Structure:     []string{},
			MainBranch:    "main",
			RecentCommits: []string{},
		},
		Params: api.CCChatParams{
			Model:       "__proxy_auth_probe__",
			Messages:    []api.CCMessage{{Role: "user", Content: []api.CCContentPart{{Type: "text", Text: ptr("ping")}}}},
			Tools:       []any{},
			MaxTokens:   1,
			Temperature: 0,
			Stream:      true,
		},
		ThreadID: uuid.New().String(),
	}
	body, err := json.Marshal(probe)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.BaseURL+"/alpha/generate", bytes.NewReader(body))
	if err != nil {
		return err
	}
	setCLIHeaders(req, probe.ThreadID)
	req.Header.Set("Authorization", "Bearer "+sanitizeAPIKey(apiKey))

	resp, err := p.Client.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach CommandCode: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("CommandCode rejected the key %s", MaskSecret(apiKey))
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

// sanitizeAPIKey removes common copy/paste artifacts from an API key:
// surrounding quotes, repeated "Bearer" prefixes, whitespace and zero-width
// characters. A key pasted with any of these is otherwise sent verbatim and
// rejected upstream with 401.
func sanitizeAPIKey(raw string) string {
	key := strings.TrimSpace(raw)
	key = strings.Map(func(r rune) rune {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff':
			return -1
		}
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, key)

	for {
		trimmed := strings.Trim(key, "\"'`")
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "bearer") {
			trimmed = strings.TrimSpace(trimmed[len("bearer"):])
		}
		trimmed = strings.Trim(trimmed, "\"'`")
		if trimmed == key {
			return key
		}
		key = trimmed
	}
}

// requestAPIKey reads the client key from every supported source: headers,
// query string, cookies and JSON body fields. It returns the first valid
// user_ key in that order; if none is valid, the first credential found
// (diagnostic), or "" when there is none.
func requestAPIKey(r *http.Request, body []byte) string {
	credentials := CredentialSources(r, body)
	if len(credentials) == 0 {
		return ""
	}
	for _, cred := range credentials {
		if looksLikeCommandCodeKey(cred.Key) {
			return cred.Key
		}
	}
	return credentials[0].Key
}

// resolveAPIKey picks the API key to use upstream and where it came from.
// CommandCode keys start with "user_". "required" never uses the server key for
// chat requests: every client must send its own key. "auto" accepts a client
// user_ key and otherwise falls back to the server key. "server" always uses the
// configured key; "client" always uses the client key.
func resolveAPIKey(clientKey, serverKey, mode string) (apiKey, source string) {
	serverKey = sanitizeAPIKey(serverKey)

	switch mode {
	case APIKeyModeRequired:
		return clientKey, "client"
	case APIKeyModeServer:
		if serverKey != "" {
			return serverKey, "server"
		}
		return clientKey, "client"
	case APIKeyModeClient:
		if clientKey != "" {
			return clientKey, "client"
		}
		return serverKey, "server"
	}

	switch {
	case clientKey == "":
		return serverKey, "server"
	case strings.HasPrefix(clientKey, commandCodeKeyPrefix):
		return clientKey, "client"
	case serverKey != "":
		return serverKey, "server"
	default:
		return clientKey, "client"
	}
}

// NormalizeAPIKeyMode validates an API key mode, defaulting to required.
func NormalizeAPIKeyMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case APIKeyModeServer:
		return APIKeyModeServer
	case APIKeyModeClient:
		return APIKeyModeClient
	case APIKeyModeAuto:
		return APIKeyModeAuto
	default:
		return APIKeyModeRequired
	}
}

// looksLikeCommandCodeKey reports whether a key has the CommandCode prefix.
func looksLikeCommandCodeKey(key string) bool {
	return strings.HasPrefix(key, commandCodeKeyPrefix)
}

type contextKey string

const loggedRequestKey contextKey = "loggedRequest"

func (p *Proxy) logChatUsage(endpoint string, started time.Time, req api.OpenAIChatRequest, mappedModel, requestID, keyFP string, status int, usage *api.OpenAIUsage, errMsg string) {
	if p.Usage == nil {
		return
	}
	rec := UsageRecord{
		Timestamp:   started.UTC().Format(time.RFC3339Nano),
		RequestID:   requestID,
		Endpoint:    endpoint,
		KeyFP:       keyFP,
		Model:       req.Model,
		MappedModel: mappedModel,
		Stream:      req.Stream,
		Status:      status,
		DurationMS:  time.Since(started).Milliseconds(),
		Error:       errMsg,
	}
	if usage != nil {
		rec.InputTokens = usage.PromptTokens
		rec.OutputTokens = usage.CompletionTokens
		rec.TotalTokens = usage.TotalTokens
		if usage.PromptTokensDetails != nil {
			rec.CacheReadTokens = usage.PromptTokensDetails.CachedTokens
		}
	}
	p.Usage.Write(rec)
}

func toOpenAIUsage(u *struct {
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	CachedInputTokens int `json:"cachedInputTokens"`
	InputTokenDetails *struct {
		NoCacheTokens   int `json:"noCacheTokens"`
		CacheReadTokens int `json:"cacheReadTokens"`
	} `json:"inputTokenDetails"`
}) *api.OpenAIUsage {
	if u == nil {
		return nil
	}
	cacheRead := u.CachedInputTokens
	if cacheRead == 0 && u.InputTokenDetails != nil {
		cacheRead = u.InputTokenDetails.CacheReadTokens
	}
	usage := &api.OpenAIUsage{
		PromptTokens:     u.InputTokens,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      u.InputTokens + u.OutputTokens,
	}
	if cacheRead > 0 {
		usage.PromptTokensDetails = &api.PromptTokensDetails{CachedTokens: cacheRead}
	}
	return usage
}

// HandleChatCompletions handles the /v1/chat/completions endpoint
func (p *Proxy) HandleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		p.writeOpenAIError(w, http.StatusMethodNotAllowed, "Method not allowed", "invalid_request_error")
		return
	}

	started := time.Now()
	requestID := "chatcmpl-" + uuid.New().String()[:29]
	if info := SummaryFromContext(r.Context()); info != nil {
		info.ID = requestID[len(requestID)-8:]
	}
	endpoint := r.URL.Path
	var loggedReq api.OpenAIChatRequest
	mappedModel := ""
	keyFP := ""
	status := http.StatusOK
	var usage *api.OpenAIUsage
	errMsg := ""
	logUsage := func() {
		p.logChatUsage(endpoint, started, loggedReq, mappedModel, requestID, keyFP, status, usage, errMsg)
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodySize))
	if err != nil {
		status = http.StatusBadRequest
		errMsg = "failed to read body"
		logUsage()
		p.writeOpenAIError(w, http.StatusBadRequest, "Failed to read body", "invalid_request_error")
		return
	}
	if alreadyLogged, _ := r.Context().Value(loggedRequestKey).(bool); !alreadyLogged {
		p.LogRequest(r, body)
	}

	apiKey, keySource := resolveAPIKey(requestAPIKey(r, body), p.APIKey, p.APIKeyMode)
	keyFP = FingerprintSecret(apiKey)
	if info := SummaryFromContext(r.Context()); info != nil {
		info.KeyMask = MaskSecret(apiKey)
	}
	p.LogKeyDecision(r.URL.Path, keySource, apiKey)
	if apiKey == PlaceholderAPIKey {
		status = http.StatusUnauthorized
		errMsg = "placeholder api key"
		logUsage()
		p.writeOpenAIError(w, http.StatusUnauthorized, placeholderKeyMessage, "authentication_error")
		return
	}
	if apiKey == "" {
		status = http.StatusUnauthorized
		errMsg = "missing api key"
		logUsage()
		p.writeOpenAIError(w, http.StatusUnauthorized,
			"API key required. Send your own CommandCode API key (it starts with user_) in the Authorization header.",
			"authentication_error")
		return
	}
	if p.APIKeyMode == APIKeyModeRequired && !looksLikeCommandCodeKey(apiKey) {
		status = http.StatusUnauthorized
		errMsg = "invalid api key format"
		logUsage()
		p.writeOpenAIError(w, http.StatusUnauthorized,
			fmt.Sprintf("Invalid API key %s: CommandCode keys start with user_. Get yours at https://commandcode.ai/settings/keys.", MaskSecret(apiKey)),
			"authentication_error")
		return
	}

	p.debugf("[DEBUG] Client request body: %s", truncateLog(string(body)))

	var openAIReq api.OpenAIChatRequest
	if err := json.Unmarshal(body, &openAIReq); err != nil {
		status = http.StatusBadRequest
		errMsg = "invalid json"
		logUsage()
		p.writeOpenAIError(w, http.StatusBadRequest, fmt.Sprintf("Invalid JSON: %s", err.Error()), "invalid_request_error")
		return
	}
	loggedReq = openAIReq

	if len(openAIReq.Messages) == 0 {
		status = http.StatusBadRequest
		errMsg = "missing messages"
		logUsage()
		p.writeOpenAIError(w, http.StatusBadRequest, "messages array is required", "invalid_request_error")
		return
	}

	// Build CommandCode request
	ccBody, err := p.BuildRequest(openAIReq)
	if err != nil {
		status = http.StatusInternalServerError
		errMsg = "failed to build request"
		logUsage()
		p.writeOpenAIError(w, http.StatusInternalServerError, "Failed to build request", "server_error")
		return
	}
	mappedModel = ccBody.Params.Model
	if info := SummaryFromContext(r.Context()); info != nil {
		info.Model = mappedModel
	}

	// Create upstream request
	ccReq, err := p.CreateUpstreamRequest(r.Context(), ccBody, apiKey)
	if err != nil {
		status = http.StatusInternalServerError
		errMsg = "failed to create upstream request"
		logUsage()
		p.writeOpenAIError(w, http.StatusInternalServerError, "Failed to create upstream request", "server_error")
		return
	}

	// Call upstream
	ccResp, err := p.CallUpstream(ccReq)
	if err != nil {
		status = http.StatusBadGateway
		errMsg = err.Error()
		logUsage()
		p.writeOpenAIError(w, http.StatusBadGateway, err.Error(), "api_error")
		return
	}
	defer ccResp.Body.Close()

	if ccResp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(ccResp.Body)
		safeErrBody := RedactSecrets(summarizeForLog(string(errBody)))
		message := fmt.Sprintf("Upstream error: %s", safeErrBody)
		if p.LogRequests && p.Verbose {
			log.Printf("[ERROR] Upstream returned %d: %s", ccResp.StatusCode, safeErrBody)
		}
		if ccResp.StatusCode == http.StatusUnauthorized {
			message = fmt.Sprintf("CommandCode rejected the API key sent by the proxy (source: %s, key: %s). If the same key works elsewhere, compare fingerprints: a different fp means it is a different key. Verify or rotate it at https://commandcode.ai/settings/keys. Upstream: %s", keySource, MaskSecret(apiKey), safeErrBody)
			if p.LogRequests && p.Verbose {
				log.Printf("[ERROR] Rejected key source=%s key=%s reference_key=%s", keySource, MaskSecret(apiKey), MaskSecret(p.APIKey))
			}
		}
		status, errType, retryAfter := classifyUpstreamError(ccResp.StatusCode, safeErrBody)
		if retryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		}
		errMsg = fmt.Sprintf("upstream %d", ccResp.StatusCode)
		logUsage()
		p.writeOpenAIError(w, status, message, errType)
		return
	}

	created := time.Now().Unix()

	if openAIReq.Stream {
		usage = p.StreamResponse(w, r, ccResp, requestID, ccBody.Params.Model, created)
	} else {
		usage = p.NonStreamResponse(r.Context(), w, ccResp, requestID, ccBody.Params.Model, created)
	}
	logUsage()
}

// StreamResponse handles streaming response from CommandCode to OpenAI SSE
func (p *Proxy) StreamResponse(w http.ResponseWriter, r *http.Request, ccResp *http.Response, requestID, model string, created int64) *api.OpenAIUsage {
	flusher, ok := w.(http.Flusher)
	if !ok {
		p.writeOpenAIError(w, http.StatusInternalServerError, "Streaming not supported", "server_error")
		return nil
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	reader := bufio.NewReader(ccResp.Body)
	sentRole := false
	toolCallIndex := 0
	toolCallIndexes := map[string]int{}
	var finalUsage *api.OpenAIUsage

	for {
		select {
		case <-r.Context().Done():
			return finalUsage
		default:
		}

		raw, _ := reader.ReadBytes('\n')
		if len(raw) == 0 {
			break
		}
		line := strings.TrimSpace(string(raw))
		if line == "" {
			continue
		}
		p.debugf("[DEBUG] CommandCode stream line: %s", truncateLog(line))

		var event api.CCStreamEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}

		switch event.Type {
		case "text-delta":
			delta := api.OpenAIDelta{Content: event.Text}
			if !sentRole {
				delta.Role = "assistant"
				sentRole = true
			}
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{Index: 0, Delta: &delta}},
			})

		case "reasoning", "reasoning-delta":
			delta := api.OpenAIDelta{ReasoningContent: event.Reasoning}
			if !sentRole {
				delta.Role = "assistant"
				sentRole = true
			}
			if delta.ReasoningContent == "" {
				delta.ReasoningContent = event.Text
			}
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{Index: 0, Delta: &delta}},
			})

		case "tool-use":
			toolCalls := []api.OpenAIDeltaToolCall{{
				Index:    toolCallIndex,
				ID:       event.ToolCallID,
				Type:     "function",
				Function: &api.OpenAIDeltaFunction{Name: event.ToolName},
			}}
			delta := api.OpenAIDelta{ToolCalls: toolCalls}
			if !sentRole {
				delta.Role = "assistant"
				sentRole = true
			}
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{Index: 0, Delta: &delta}},
			})
			toolCallIndex++

		case "tool-delta":
			toolCalls := []api.OpenAIDeltaToolCall{{
				Index:    toolCallIndex - 1,
				Function: &api.OpenAIDeltaFunction{Arguments: event.Text},
			}}
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{Index: 0, Delta: &api.OpenAIDelta{ToolCalls: toolCalls}}},
			})

		case "tool-input-start":
			if _, ok := toolCallIndexes[event.ID]; !ok {
				toolCallIndexes[event.ID] = toolCallIndex
				toolCallIndex++
			}
			delta := api.OpenAIDelta{ToolCalls: []api.OpenAIDeltaToolCall{{
				Index: toolCallIndexes[event.ID],
				ID:    event.ID,
				Type:  "function",
				Function: &api.OpenAIDeltaFunction{
					Name: event.ToolName,
				},
			}}}
			if !sentRole {
				delta.Role = "assistant"
				sentRole = true
			}
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{Index: 0, Delta: &delta}},
			})

		case "tool-input-delta":
			idx, ok := toolCallIndexes[event.ID]
			if !ok {
				idx = toolCallIndex
				toolCallIndexes[event.ID] = idx
				toolCallIndex++
			}
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{Index: 0, Delta: &api.OpenAIDelta{ToolCalls: []api.OpenAIDeltaToolCall{{
					Index:    idx,
					Function: &api.OpenAIDeltaFunction{Arguments: event.Delta},
				}}}}},
			})

		case "tool-call":
			if _, alreadyStreamed := toolCallIndexes[event.ToolCallID]; alreadyStreamed {
				continue
			}
			idx := toolCallIndex
			toolCallIndexes[event.ToolCallID] = idx
			toolCallIndex++
			args := ""
			if event.Input != nil {
				if data, err := json.Marshal(event.Input); err == nil {
					args = string(data)
				}
			}
			delta := api.OpenAIDelta{ToolCalls: []api.OpenAIDeltaToolCall{{
				Index: idx,
				ID:    event.ToolCallID,
				Type:  "function",
				Function: &api.OpenAIDeltaFunction{
					Name:      event.ToolName,
					Arguments: args,
				},
			}}}
			if !sentRole {
				delta.Role = "assistant"
				sentRole = true
			}
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{Index: 0, Delta: &delta}},
			})

		case "finish":
			reason := normalizeFinishReason(event.FinishReason)
			p.WriteSSE(w, flusher, api.OpenAIChatResponse{
				ID:      requestID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   model,
				Choices: []api.OpenAIChoice{{
					Index:        0,
					Delta:        &api.OpenAIDelta{},
					FinishReason: &reason,
				}},
			})
			if event.TotalUsage != nil {
				finalUsage = toOpenAIUsage(event.TotalUsage)
				p.WriteSSE(w, flusher, api.OpenAIChatResponse{
					ID:      requestID,
					Object:  "chat.completion.chunk",
					Created: created,
					Model:   model,
					Choices: []api.OpenAIChoice{},
					Usage:   finalUsage,
				})
			}
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case "error":
			if p.LogRequests && p.Verbose {
				log.Printf("[ERROR] Stream error: %v", event.Error)
			}
		}
	}

	return finalUsage
}

// WriteSSE writes a Server-Sent Event
func (p *Proxy) WriteSSE(w io.Writer, flusher http.Flusher, resp api.OpenAIChatResponse) {
	data, _ := json.Marshal(resp)
	fmt.Fprintf(w, "data: %s\n\n", data)
	flusher.Flush()
}

// NonStreamResponse handles non-streaming response
func (p *Proxy) NonStreamResponse(ctx context.Context, w http.ResponseWriter, ccResp *http.Response, requestID, model string, created int64) *api.OpenAIUsage {
	reader := bufio.NewReader(ccResp.Body)

	var content strings.Builder
	var reasoning strings.Builder
	var inputTokens, outputTokens, cacheReadTokens int
	var hasToolCalls bool
	var toolCalls []api.ToolCall
	toolCallByID := map[string]int{}
	toolInputBuffers := map[string]*strings.Builder{}

	for {
		select {
		case <-ctx.Done():
			usage := &api.OpenAIUsage{
				PromptTokens:     inputTokens,
				CompletionTokens: outputTokens,
				TotalTokens:      inputTokens + outputTokens,
			}
			if cacheReadTokens > 0 {
				usage.PromptTokensDetails = &api.PromptTokensDetails{CachedTokens: cacheReadTokens}
			}
			return usage
		default:
		}

		raw, _ := reader.ReadBytes('\n')
		if len(raw) == 0 {
			break
		}
		line := strings.TrimSpace(string(raw))
		if line == "" {
			continue
		}
		p.debugf("[DEBUG] CommandCode stream line: %s", truncateLog(line))

		var event api.CCStreamEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}

		switch event.Type {
		case "text-delta":
			content.WriteString(event.Text)
		case "reasoning", "reasoning-delta":
			t := event.Reasoning
			if t == "" {
				t = event.Text
			}
			reasoning.WriteString(t)
		case "tool-use":
			hasToolCalls = true
			toolCallByID[event.ToolCallID] = len(toolCalls)
			toolCalls = append(toolCalls, api.ToolCall{
				ID:   event.ToolCallID,
				Type: "function",
				Function: api.FunctionCall{
					Name:      event.ToolName,
					Arguments: "",
				},
			})
		case "tool-delta":
			if len(toolCalls) > 0 {
				toolCalls[len(toolCalls)-1].Function.Arguments += event.Text
			}
		case "tool-input-start":
			hasToolCalls = true
			toolCallByID[event.ID] = len(toolCalls)
			toolInputBuffers[event.ID] = &strings.Builder{}
			toolCalls = append(toolCalls, api.ToolCall{
				ID:   event.ID,
				Type: "function",
				Function: api.FunctionCall{
					Name:      event.ToolName,
					Arguments: "",
				},
			})
		case "tool-input-delta":
			if b := toolInputBuffers[event.ID]; b != nil {
				b.WriteString(event.Delta)
			}
			if idx, ok := toolCallByID[event.ID]; ok {
				toolCalls[idx].Function.Arguments += event.Delta
			}
		case "tool-call":
			hasToolCalls = true
			args := ""
			if event.Input != nil {
				if data, err := json.Marshal(event.Input); err == nil {
					args = string(data)
				}
			}
			if idx, ok := toolCallByID[event.ToolCallID]; ok {
				toolCalls[idx].Function.Name = event.ToolName
				if args != "" {
					toolCalls[idx].Function.Arguments = args
				}
			} else {
				toolCallByID[event.ToolCallID] = len(toolCalls)
				toolCalls = append(toolCalls, api.ToolCall{
					ID:   event.ToolCallID,
					Type: "function",
					Function: api.FunctionCall{
						Name:      event.ToolName,
						Arguments: args,
					},
				})
			}
		case "finish":
			if u := toOpenAIUsage(event.TotalUsage); u != nil {
				inputTokens = u.PromptTokens
				outputTokens = u.CompletionTokens
				if u.PromptTokensDetails != nil {
					cacheReadTokens = u.PromptTokensDetails.CachedTokens
				}
			}
		case "error":
			if p.LogRequests && p.Verbose {
				log.Printf("[ERROR] Stream error: %v", event.Error)
			}
		}
	}

	msg := &api.OpenAIMessage{
		Role:             "assistant",
		Content:          content.String(),
		ReasoningContent: reasoning.String(),
	}
	finishReason := "stop"
	if hasToolCalls {
		msg.Content = nil
		msg.ToolCalls = toolCalls
		finishReason = "tool_calls"
	}

	usage := &api.OpenAIUsage{
		PromptTokens:     inputTokens,
		CompletionTokens: outputTokens,
		TotalTokens:      inputTokens + outputTokens,
	}
	if cacheReadTokens > 0 {
		usage.PromptTokensDetails = &api.PromptTokensDetails{CachedTokens: cacheReadTokens}
	}

	response := api.OpenAIChatResponse{
		ID:      requestID,
		Object:  "chat.completion",
		Created: created,
		Model:   model,
		Choices: []api.OpenAIChoice{{
			Index:        0,
			Message:      msg,
			FinishReason: &finishReason,
		}},
		Usage: usage,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
	return usage
}

func (p *Proxy) HandleResponses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		p.writeOpenAIError(w, http.StatusMethodNotAllowed, "Method not allowed", "invalid_request_error")
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodySize))
	if err != nil {
		p.writeOpenAIError(w, http.StatusBadRequest, "Failed to read body", "invalid_request_error")
		return
	}

	p.LogRequest(r, body)
	r = r.WithContext(context.WithValue(r.Context(), loggedRequestKey, true))

	// Keep a key found in the original payload available to the chat handler,
	// which only sees the rewritten body.
	if r.Header.Get("Authorization") == "" {
		if key := requestAPIKey(r, body); key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
	}

	p.debugf("[DEBUG] Client responses request body: %s", truncateLog(string(body)))

	var responsesReq api.OpenAIResponsesRequest
	if err := json.Unmarshal(body, &responsesReq); err != nil {
		p.writeOpenAIError(w, http.StatusBadRequest, fmt.Sprintf("Invalid JSON: %s", err.Error()), "invalid_request_error")
		return
	}

	chatReq, err := responsesToChatRequest(responsesReq)
	if err != nil {
		p.writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error")
		return
	}
	rewritten, err := json.Marshal(chatReq)
	if err != nil {
		p.writeOpenAIError(w, http.StatusInternalServerError, "Failed to build request", "server_error")
		return
	}

	r.Body = io.NopCloser(bytes.NewReader(rewritten))
	r.ContentLength = int64(len(rewritten))
	p.HandleChatCompletions(w, r)
}

func responsesToChatRequest(req api.OpenAIResponsesRequest) (api.OpenAIChatRequest, error) {
	messages, err := responsesInputToMessages(req.Input)
	if err != nil {
		return api.OpenAIChatRequest{}, err
	}
	if req.Instructions != nil {
		messages = append([]api.OpenAIMessage{{Role: "system", Content: req.Instructions}}, messages...)
	}

	maxTokens := req.MaxCompletionTokens
	if maxTokens == nil {
		maxTokens = req.MaxOutputTokens
	}
	if maxTokens == nil {
		maxTokens = req.MaxTokens
	}

	return api.OpenAIChatRequest{
		Model:               req.Model,
		Messages:            messages,
		Temperature:         req.Temperature,
		MaxTokens:           req.MaxTokens,
		MaxCompletionTokens: maxTokens,
		Stream:              req.Stream,
		Tools:               req.Tools,
		ToolChoice:          req.ToolChoice,
		ParallelToolCalls:   req.ParallelToolCalls,
		ResponseFormat:      req.ResponseFormat,
		Stop:                req.Stop,
		TopP:                req.TopP,
		User:                req.User,
	}, nil
}

func responsesInputToMessages(input any) ([]api.OpenAIMessage, error) {
	switch v := input.(type) {
	case nil:
		return nil, nil
	case string:
		return []api.OpenAIMessage{{Role: "user", Content: v}}, nil
	case []any:
		if messages := responseItemsToMessages(v); len(messages) > 0 {
			return messages, nil
		}
		return []api.OpenAIMessage{{Role: "user", Content: v}}, nil
	default:
		return nil, fmt.Errorf("unsupported responses input type %T: expected string or array", input)
	}
}

func responseItemsToMessages(items []any) []api.OpenAIMessage {
	messages := make([]api.OpenAIMessage, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		if role == "" {
			role = "user"
		}
		content := m["content"]
		if content == nil {
			content = m["text"]
		}
		if content == nil {
			content = m["input"]
		}
		messages = append(messages, api.OpenAIMessage{Role: role, Content: content})
	}
	return messages
}

// HandleKeyCheck reports which API key would be used for a request and whether
// CommandCode accepts it. The key itself is never returned.
func (p *Proxy) HandleKeyCheck(w http.ResponseWriter, r *http.Request) {
	p.LogRequest(r, nil)
	clientKey := requestAPIKey(r, nil)
	apiKey, keySource := resolveAPIKey(clientKey, p.APIKey, p.APIKeyMode)
	diagnosticOnly := false
	// In required mode the configured key is never used for chat, but it is
	// still useful to verify it from the endpoint while bringing the service up.
	if clientKey == "" && apiKey == "" && p.APIKey != "" {
		apiKey = p.APIKey
		keySource = "server"
		diagnosticOnly = true
	}

	response := map[string]any{
		"source":        keySource,
		"key":           MaskSecret(apiKey),
		"fingerprint":   FingerprintSecret(apiKey),
		"configured":    apiKey != "",
		"mode":          p.APIKeyMode,
		"valid":         false,
		"used_for_chat": !diagnosticOnly,
	}
	if p.APIKey != "" {
		response["reference_fingerprint"] = FingerprintSecret(p.APIKey)
		response["matches_reference"] = FingerprintSecret(apiKey) == FingerprintSecret(p.APIKey)
	}
	if diagnosticOnly {
		response["note"] = "required mode: the configured key is only checked here, never used for chat"
	}
	if apiKey == PlaceholderAPIKey {
		response["error"] = placeholderKeyMessage
	} else if apiKey == "" {
		response["error"] = "no API key available"
	} else if err := p.CheckAPIKey(r.Context(), apiKey); err != nil {
		response["error"] = err.Error()
		if p.LogRequests && p.Verbose {
			log.Printf("[AUTH] check mode=%s source=%s key=%s status=invalid error=%q", p.APIKeyMode, keySource, MaskSecret(apiKey), err.Error())
		}
	} else {
		response["valid"] = true
		if p.LogRequests && p.Verbose {
			log.Printf("[AUTH] check mode=%s source=%s key=%s status=valid", p.APIKeyMode, keySource, MaskSecret(apiKey))
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// HandleModels handles the /v1/models endpoint
func (p *Proxy) HandleModels(w http.ResponseWriter, r *http.Request) {
	models := api.OpenAIModelList{
		Object: "list",
		Data: []api.OpenAIModel{
			// MoonshotAI
			{ID: "moonshotai/Kimi-K3.1-Pro", Object: "model", Created: 0, OwnedBy: "moonshotai", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 2.00, OutputPerMillion: 10.00, CacheReadPerMillion: 0.20}},
			{ID: "moonshotai/Kimi-K3", Object: "model", Created: 0, OwnedBy: "moonshotai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 3.00, OutputPerMillion: 15.00, CacheReadPerMillion: 0.30}},
			{ID: "moonshotai/Kimi-K2.7-Code", Object: "model", Created: 0, OwnedBy: "moonshotai", ContextLength: 256000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.95, OutputPerMillion: 4.00, CacheReadPerMillion: 0.19}},
			{ID: "moonshotai/Kimi-K2.7-Code-Highspeed", Object: "model", Created: 0, OwnedBy: "moonshotai", ContextLength: 262000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.90, OutputPerMillion: 8.00, CacheReadPerMillion: 0.38}},
			{ID: "moonshotai/Kimi-K2.6", Object: "model", Created: 0, OwnedBy: "moonshotai", ContextLength: 256000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.95, OutputPerMillion: 4.00, CacheReadPerMillion: 0.16}},
			{ID: "moonshotai/Kimi-K2.5", Object: "model", Created: 0, OwnedBy: "moonshotai", ContextLength: 256000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.60, OutputPerMillion: 3.00, CacheReadPerMillion: 0.10}},
			// ZhipuAI
			{ID: "zai-org/GLM-5.3", Object: "model", Created: 0, OwnedBy: "zhipuai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.40, OutputPerMillion: 4.40, CacheReadPerMillion: 0.26}},
			{ID: "z-ai/glm-5.3-flash", Object: "model", Created: 0, OwnedBy: "zhipuai", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.15, OutputPerMillion: 0.50, CacheReadPerMillion: 0.03}},
			{ID: "z-ai/glm-5.3-flashx", Object: "model", Created: 0, OwnedBy: "zhipuai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.37, OutputPerMillion: 1.25, CacheReadPerMillion: 0.075}},
			{ID: "zai-org/GLM-5.2", Object: "model", Created: 0, OwnedBy: "zhipuai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.40, OutputPerMillion: 4.40, CacheReadPerMillion: 0.26}},
			{ID: "zai-org/GLM-5.2-Fast", Object: "model", Created: 0, OwnedBy: "zhipuai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 3.00, OutputPerMillion: 10.25, CacheReadPerMillion: 0.50}},
			{ID: "zai-org/GLM-5.1", Object: "model", Created: 0, OwnedBy: "zhipuai", ContextLength: 200000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.40, OutputPerMillion: 4.40, CacheReadPerMillion: 0.26}},
			{ID: "zai-org/GLM-5", Object: "model", Created: 0, OwnedBy: "zhipuai", ContextLength: 200000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.00, OutputPerMillion: 3.20, CacheReadPerMillion: 0.20}},
			// MiniMax
			{ID: "MiniMaxAI/MiniMax-M3", Object: "model", Created: 0, OwnedBy: "minimaxai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.30, OutputPerMillion: 1.20, CacheReadPerMillion: 0.06}},
			{ID: "minimax/minimax-m3.1-flash", Object: "model", Created: 0, OwnedBy: "minimaxai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.15, OutputPerMillion: 0.60, CacheReadPerMillion: 0.015}},
			{ID: "MiniMaxAI/MiniMax-M2.7", Object: "model", Created: 0, OwnedBy: "minimaxai", ContextLength: 200000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.30, OutputPerMillion: 1.20, CacheReadPerMillion: 0.06}},
			{ID: "MiniMaxAI/MiniMax-M2.5", Object: "model", Created: 0, OwnedBy: "minimaxai", ContextLength: 200000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.30, OutputPerMillion: 1.20, CacheReadPerMillion: 0.03}},
			{ID: "minimax/minimax-m4", Object: "model", Created: 0, OwnedBy: "minimaxai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.80, OutputPerMillion: 3.10, CacheReadPerMillion: 0.05}},
			// DeepSeek
			{ID: "deepseek/deepseek-v4.1-flash", Object: "model", Created: 0, OwnedBy: "deepseek", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.15, OutputPerMillion: 0.60, CacheReadPerMillion: 0.003}},
			{ID: "deepseek/deepseek-v4.1-flash-fast", Object: "model", Created: 0, OwnedBy: "deepseek", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.16, OutputPerMillion: 0.58, CacheReadPerMillion: 0.016}},
			{ID: "deepseek/deepseek-v4-pro", Object: "model", Created: 0, OwnedBy: "deepseek", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.66, OutputPerMillion: 1.98, CacheReadPerMillion: 0.022}},
			{ID: "deepseek/deepseek-v4-flash", Object: "model", Created: 0, OwnedBy: "deepseek", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.15, OutputPerMillion: 0.60, CacheReadPerMillion: 0.003}},
			{ID: "deepseek/deepseek-v4-flash-fast", Object: "model", Created: 0, OwnedBy: "deepseek", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.28, OutputPerMillion: 0.56, CacheReadPerMillion: 0.07}},
			{ID: "deepseek/deepseek-v4-flash-vision-exp", Object: "model", Created: 0, OwnedBy: "deepseek", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.15, OutputPerMillion: 0.60, CacheReadPerMillion: 0.003}},
			// Qwen
			{ID: "Qwen/Qwen3.8-Max", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 2.00, OutputPerMillion: 6.00, CacheReadPerMillion: 0.25}},
			{ID: "Qwen/Qwen3.8-Max-0902", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 2.00, OutputPerMillion: 6.00, CacheReadPerMillion: 0.25}},
			{ID: "Qwen/Qwen3.8-Omni-Flash", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.15, OutputPerMillion: 0.47, CacheReadPerMillion: 0.016}},
			{ID: "Qwen/Qwen3.8-Flash", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.16, OutputPerMillion: 0.47, CacheReadPerMillion: 0.016}},
			{ID: "Qwen/Qwen3.8-27B", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.40, OutputPerMillion: 3.00, CacheReadPerMillion: 0.04}},
			{ID: "Qwen/Qwen3.7-Max", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 2.50, OutputPerMillion: 7.50, CacheReadPerMillion: 0.50}},
			{ID: "Qwen/Qwen3.7-Plus", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.40, OutputPerMillion: 1.60, CacheReadPerMillion: 0.08}},
			{ID: "Qwen/Qwen3.7-Flash", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.03, OutputPerMillion: 0.13, CacheReadPerMillion: 0.006}},
			{ID: "Qwen/Qwen3.6-Max-Preview", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 200000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.30, OutputPerMillion: 7.80, CacheReadPerMillion: 0.26}},
			{ID: "Qwen/Qwen3.6-Plus", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 200000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.50, OutputPerMillion: 3.00, CacheReadPerMillion: 0.10}},
			{ID: "Qwen/Qwen4-Max", Object: "model", Created: 0, OwnedBy: "qwen", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.50, OutputPerMillion: 4.50, CacheReadPerMillion: 0.075}},
			// StepFun
			{ID: "stepfun/Step-3.7-Flash", Object: "model", Created: 0, OwnedBy: "stepfun", ContextLength: 256000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.20, OutputPerMillion: 1.15, CacheReadPerMillion: 0.04}},
			{ID: "stepfun/Step-3.5-Flash", Object: "model", Created: 0, OwnedBy: "stepfun", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.09, OutputPerMillion: 0.30, CacheReadPerMillion: 0.02}},
			// Xiaomi
			{ID: "xiaomi/mimo-v2.6-pro", Object: "model", Created: 0, OwnedBy: "xiaomi", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.435, OutputPerMillion: 0.87, CacheReadPerMillion: 0.0036}},
			{ID: "xiaomi/mimo-v2.6-flash", Object: "model", Created: 0, OwnedBy: "xiaomi", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.14, OutputPerMillion: 0.28, CacheReadPerMillion: 0.0028}},
			// NVIDIA
			{ID: "nvidia/nemotron-3-ultra-550b-a55b", Object: "model", Created: 0, OwnedBy: "nvidia", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.60, OutputPerMillion: 2.40, CacheReadPerMillion: 0.12}},
			{ID: "nvidia/nemotron-3.5-super-vl", Object: "model", Created: 0, OwnedBy: "nvidia", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.20, OutputPerMillion: 0.50, CacheReadPerMillion: 0.04}},
			// Tencent
			{ID: "tencent/hy3-paid", Object: "model", Created: 0, OwnedBy: "tencent", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.14, OutputPerMillion: 0.58, CacheReadPerMillion: 0.035}},
			{ID: "tencent/hy4-preview", Object: "model", Created: 0, OwnedBy: "tencent", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.834, OutputPerMillion: 2.501, CacheReadPerMillion: 0.042}},
			{ID: "tencent/hy4-flash", Object: "model", Created: 0, OwnedBy: "tencent", ContextLength: 1024000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.07, OutputPerMillion: 0.281, CacheReadPerMillion: 0.003}},
			{ID: "tencent/hy4", Object: "model", Created: 0, OwnedBy: "tencent", ContextLength: 1024000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.834, OutputPerMillion: 2.501, CacheReadPerMillion: 0.042}},
			// OpenAI
			{ID: "gpt-6-luna", Object: "model", Created: 0, OwnedBy: "openai", ContextLength: 1050000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.10, OutputPerMillion: 0.50, CacheReadPerMillion: 0.01}},
			{ID: "gpt-5.6-luna", Object: "model", Created: 0, OwnedBy: "openai", ContextLength: 1050000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.20, OutputPerMillion: 1.20, CacheReadPerMillion: 0.02}},
			// xAI
			{ID: "xai/grok-4.5", Object: "model", Created: 0, OwnedBy: "xai", ContextLength: 500000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 2.00, OutputPerMillion: 6.00, CacheReadPerMillion: 0.50}},
			// Meituan
			{ID: "meituan/LongCat-2.0", Object: "model", Created: 0, OwnedBy: "meituan", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.30, OutputPerMillion: 1.20, CacheReadPerMillion: 0.006}},
			// inclusionAI
			{ID: "inclusionai/ling-3.1-flash", Object: "model", Created: 0, OwnedBy: "inclusionai", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.30, OutputPerMillion: 0.90, CacheReadPerMillion: 0.06}},
			{ID: "inclusionai/ling-3.1-flash-1019", Object: "model", Created: 0, OwnedBy: "inclusionai", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.30, OutputPerMillion: 0.90, CacheReadPerMillion: 0.06}},
			// Mistral AI
			{ID: "mistral/mistral-large-4", Object: "model", Created: 0, OwnedBy: "mistralai", ContextLength: 524288, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.36, OutputPerMillion: 4.18, CacheReadPerMillion: 0.14}},
			{ID: "mistral/mistral-5-flash", Object: "model", Created: 0, OwnedBy: "mistralai", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.21, OutputPerMillion: 0.60, CacheReadPerMillion: 0.025}},
			{ID: "mistral/mistral-5-nano", Object: "model", Created: 0, OwnedBy: "mistralai", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.105, OutputPerMillion: 0.30, CacheReadPerMillion: 0.0125}},
			// Meta
			{ID: "meta/muse-spark-open", Object: "model", Created: 0, OwnedBy: "meta", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.25, OutputPerMillion: 4.25, CacheReadPerMillion: 0.15}},
			{ID: "meta/muse-ember", Object: "model", Created: 0, OwnedBy: "meta", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.10, OutputPerMillion: 0.50, CacheReadPerMillion: 0.004}},
			{ID: "meta/muse-ember-1.1", Object: "model", Created: 0, OwnedBy: "meta", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.07, OutputPerMillion: 0.35, CacheReadPerMillion: 0.002}},
			// Thinking Machines
			{ID: "thinkingmachines/inkling", Object: "model", Created: 0, OwnedBy: "thinkingmachines", ContextLength: 256000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.00, OutputPerMillion: 4.05, CacheReadPerMillion: 0.17}},
			{ID: "thinkingmachines/inkling-small", Object: "model", Created: 0, OwnedBy: "thinkingmachines", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.50, OutputPerMillion: 1.20, CacheReadPerMillion: 0.10}},
			{ID: "thinkingmachines/inkling-2-mini", Object: "model", Created: 0, OwnedBy: "thinkingmachines", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.075, OutputPerMillion: 0.30, CacheReadPerMillion: 0.015}},
			{ID: "thinkingmachines/inkling-2-small", Object: "model", Created: 0, OwnedBy: "thinkingmachines", ContextLength: 1000000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.30, OutputPerMillion: 1.00, CacheReadPerMillion: 0.03}},
			// Ornith
			{ID: "ornith/ornith-1.5-122b", Object: "model", Created: 0, OwnedBy: "ornith", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.16, OutputPerMillion: 0.64, CacheReadPerMillion: 0.02}},
			// Stealth
			{ID: "stealth/glyph-cluster:free", Object: "model", Created: 0, OwnedBy: "stealth", ContextLength: 256000, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{}},
			{ID: "stealth/crux-alpha:free", Object: "model", Created: 0, OwnedBy: "stealth", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{}},
			// amazon
			{ID: "amazon/ergo-1.0", Object: "model", Created: 0, OwnedBy: "amazon", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 1.00, OutputPerMillion: 3.00, CacheReadPerMillion: 0.03}},
			// Recursive
			{ID: "recursive/flint-v1.1:free", Object: "model", Created: 0, OwnedBy: "recursive", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{}},
			// reflectionai
			{ID: "reflection/beam-contributor:free", Object: "model", Created: 0, OwnedBy: "reflectionai", ContextLength: 1048576, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{}},
			// Poolside (free)
			{ID: "poolside/laguna-s-2.1-free", Object: "model", Created: 0, OwnedBy: "poolside", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{}},
			// inclusionAI (free)
			{ID: "inclusionai/ling-3.0-flash-free", Object: "model", Created: 0, OwnedBy: "inclusionai", ContextLength: 262144, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{}},
			// subquadratic
			{ID: "subquadratic/subq-savant-1.4", Object: "model", Created: 0, OwnedBy: "subquadratic", ContextLength: 4194304, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.10, OutputPerMillion: 0.50, CacheReadPerMillion: 0.01}},
			{ID: "subquadratic/subq-savant-1.5", Object: "model", Created: 0, OwnedBy: "subquadratic", ContextLength: 4194304, MaxOutputTokens: MaxOutputTokens, Pricing: &api.ModelPricing{InputPerMillion: 0.10, OutputPerMillion: 0.50, CacheReadPerMillion: 0.01}},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(models)
}
