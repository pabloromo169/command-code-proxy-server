package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev2k6/command-code-proxy-server/internal/api"
)

// --- credenciales y modos ---

func TestNormalizeAPIKeyMode(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", APIKeyModeRequired},
		{"required", APIKeyModeRequired},
		{"REQUIRED", APIKeyModeRequired},
		{"auto", APIKeyModeAuto},
		{"server", APIKeyModeServer},
		{"client", APIKeyModeClient},
		{"bogus", APIKeyModeRequired},
	}
	for _, tc := range cases {
		if got := NormalizeAPIKeyMode(tc.in); got != tc.want {
			t.Errorf("NormalizeAPIKeyMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveAPIKey(t *testing.T) {
	cases := []struct {
		name        string
		client, srv string
		mode        string
		wantKey     string
		wantSource  string
	}{
		{"required ignora servidor", "user_client", "user_server", APIKeyModeRequired, "user_client", "client"},
		{"required sin cliente", "", "user_server", APIKeyModeRequired, "", "client"},
		{"server usa servidor", "user_client", "user_server", APIKeyModeServer, "user_server", "server"},
		{"server sin servidor cae a cliente", "user_client", "", APIKeyModeServer, "user_client", "client"},
		{"client usa cliente", "user_client", "user_server", APIKeyModeClient, "user_client", "client"},
		{"client sin cliente cae a servidor", "", "user_server", APIKeyModeClient, "user_server", "server"},
		{"auto cliente user_", "user_client", "user_server", APIKeyModeAuto, "user_client", "client"},
		{"auto cliente no-user cae a servidor", "sk-client", "user_server", APIKeyModeAuto, "user_server", "server"},
		{"auto sin cliente usa servidor", "", "user_server", APIKeyModeAuto, "user_server", "server"},
		{"auto solo cliente no-user", "sk-client", "", APIKeyModeAuto, "sk-client", "client"},
		{"modo invalido = auto", "user_client", "user_server", "bogus", "user_client", "client"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, source := resolveAPIKey(tc.client, tc.srv, tc.mode)
			if key != tc.wantKey || source != tc.wantSource {
				t.Fatalf("resolveAPIKey(%q,%q,%q) = (%q,%q), want (%q,%q)", tc.client, tc.srv, tc.mode, key, source, tc.wantKey, tc.wantSource)
			}
		})
	}
}

func TestSanitizeAndMaskSecrets(t *testing.T) {
	cases := []struct{ in, want string }{
		{" user_abc123 ", "user_abc123"},
		{"\"user_xyz\"", "user_xyz"},
		{"Bearer user_tok", "user_tok"},
		{"Bearer  Bearer user_tok ", "user_tok"},
		{"user_\u200bab", "user_ab"},
	}
	for _, tc := range cases {
		if got := sanitizeAPIKey(tc.in); got != tc.want {
			t.Errorf("sanitizeAPIKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := MaskSecret(""); got != "empty" {
		t.Errorf("MaskSecret vacio = %q, want empty", got)
	}
	m := MaskSecret("user_supersecretvalue")
	if strings.Contains(m, "supersecretvalue") || !strings.Contains(m, "fp=") || !strings.Contains(m, "len=") {
		t.Errorf("MaskSecret filtra o le falta fp/len: %q", m)
	}
	if FingerprintSecret("user_a") == FingerprintSecret("user_b") {
		t.Error("fingerprints distintos deben diferir")
	}
	red := RedactSecrets("clave user_supersecretvalue fin")
	if strings.Contains(red, "supersecretvalue") {
		t.Errorf("RedactSecrets no redacto: %q", red)
	}
}

func TestRequestAPIKeySources(t *testing.T) {
	// Header gana sobre body.
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"api_key":"user_body"}`))
	req.Header.Set("Authorization", "Bearer user_header")
	body, _ := io.ReadAll(req.Body)
	if got := requestAPIKey(req, body); got != "user_header" {
		t.Fatalf("header debe ganar: got %q", got)
	}
	// Query como única fuente.
	req2 := httptest.NewRequest(http.MethodGet, "/v1/models?api_key=user_query", nil)
	if got := requestAPIKey(req2, nil); got != "user_query" {
		t.Fatalf("query: got %q", got)
	}
	// Header invalido + body valido -> gana body (primera user_ valida).
	req4 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"api_key":"user_body"}`))
	req4.Header.Set("Authorization", "Bearer sk-invalidheader")
	body4, _ := io.ReadAll(req4.Body)
	if got := requestAPIKey(req4, body4); got != "user_body" {
		t.Fatalf("body valido debe ganar a header invalido: got %q", got)
	}
	// Solo invalida -> la primera encontrada (diagnostico).
	req5 := httptest.NewRequest(http.MethodGet, "/v1/models?api_key=sk-first", nil)
	req5.Header.Set("Authorization", "Bearer sk-header")
	if got := requestAPIKey(req5, nil); got != "sk-header" {
		t.Fatalf("sin valida debe devolver la primera: got %q", got)
	}
	// Sin fuentes -> vacio.
	req3 := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	if got := requestAPIKey(req3, nil); got != "" {
		t.Fatalf("sin fuentes debe ser vacio: got %q", got)
	}
}

// --- conversión y mapeo ---

func TestBuildRequestDefaultsAndClamp(t *testing.T) {
	p := NewProxy("")
	big := 999999
	body, err := p.BuildRequest(api.OpenAIChatRequest{
		Model: "deepseek-v4-pro", MaxTokens: &big,
		Messages: []api.OpenAIMessage{{Role: "system", Content: "S1"}, {Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if body.Params.Model != "deepseek/deepseek-v4-pro" {
		t.Errorf("modelo mapeado: got %q", body.Params.Model)
	}
	if body.Params.MaxTokens != MaxOutputTokens {
		t.Errorf("clamp: got %d, want %d", body.Params.MaxTokens, MaxOutputTokens)
	}
	if !body.Params.Stream {
		t.Error("stream upstream debe ser true siempre")
	}
	if body.Params.System != "S1" || len(body.Params.Messages) != 1 {
		t.Errorf("system extraido: system=%q msgs=%+v", body.Params.System, body.Params.Messages)
	}
	if body.Params.Temperature != 0.3 {
		t.Errorf("temperature default: got %v", body.Params.Temperature)
	}
	// max_completion_tokens gana a max_tokens.
	mt, mct := 10, 20
	body2, _ := p.BuildRequest(api.OpenAIChatRequest{Model: "m", MaxTokens: &mt, MaxCompletionTokens: &mct, Messages: []api.OpenAIMessage{{Role: "user", Content: "x"}}})
	if body2.Params.MaxTokens != 20 {
		t.Errorf("max_completion debe ganar: got %d", body2.Params.MaxTokens)
	}
}

func TestConvertMessagesAndTools(t *testing.T) {
	msgs := ConvertMessages([]api.OpenAIMessage{
		{Role: "assistant", ToolCalls: []api.ToolCall{{ID: "c1", Type: "function", Function: api.FunctionCall{Name: "ping", Arguments: `{"x":1}`}}}},
		{Role: "tool", ToolCallID: "c1", Content: "ok"},
		{Role: "tool", ToolCallID: "zzz", Content: "Error: boom"},
	}, false)
	if len(msgs) != 3 {
		t.Fatalf("msgs=%d, want 3", len(msgs))
	}
	if msgs[0].Content[0].Type != "tool-call" {
		t.Fatalf("primera parte debe ser tool-call: %+v", msgs[0].Content)
	}
	if msgs[1].Content[0].Output == nil || msgs[1].Content[0].Output.Type != "text" {
		t.Fatalf("tool ok debe ser text: %+v", msgs[1].Content[0].Output)
	}
	if msgs[2].Content[0].Output == nil || msgs[2].Content[0].Output.Type != "error-text" {
		t.Fatalf("Error: debe ser error-text: %+v", msgs[2].Content[0].Output)
	}
	if msgs[2].Content[0].ToolName == nil || *msgs[2].Content[0].ToolName != "unknown" {
		t.Fatalf("tool sin nombre conocido debe ser unknown: %+v", msgs[2].Content[0].ToolName)
	}
	tools := ConvertTools([]any{
		map[string]any{"type": "function", "function": map[string]any{"name": "ping", "description": "d", "parameters": map[string]any{"type": "object"}}},
		map[string]any{"type": "function", "function": map[string]any{"name": "bare"}},
	})
	if len(tools) != 2 {
		t.Fatalf("tools=%v", tools)
	}
	first := tools[0].(map[string]any)
	if first["name"] != "ping" || first["description"] != "d" {
		t.Fatalf("tool no convertida: %v", first)
	}
	second := tools[1].(map[string]any)
	schema, _ := second["input_schema"].(map[string]any)
	if schema["type"] != "object" {
		t.Fatalf("schema por defecto ausente: %v", second)
	}
	if got := ConvertTools(nil); len(got) != 0 {
		t.Errorf("sin tools debe ser vacio no nil: %v", got)
	}
}

func TestConvertEmptyContentHistory(t *testing.T) {
	cases := []struct {
		name string
		msg  api.OpenAIMessage
	}{
		{"assistant content null", api.OpenAIMessage{Role: "assistant", Content: nil}},
		{"assistant content cadena vacia", api.OpenAIMessage{Role: "assistant", Content: ""}},
		{"user vacio", api.OpenAIMessage{Role: "user", Content: ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msgs := ConvertMessages([]api.OpenAIMessage{tc.msg}, false)
			if len(msgs) != 1 {
				t.Fatalf("msgs=%d, want 1", len(msgs))
			}
			data, err := json.Marshal(msgs)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), `"content":null`) {
				t.Fatalf("content:null en el JSON convertido: %s", data)
			}
			if len(msgs[0].Content) != 1 || msgs[0].Content[0].Type != "text" || msgs[0].Content[0].Text == nil || *msgs[0].Content[0].Text != "" {
				t.Fatalf("debe ser un unico part de texto vacio: %+v", msgs[0].Content)
			}
		})
	}
}

func TestExtractSystemDeveloperRole(t *testing.T) {
	sys, rest := ExtractSystem([]api.OpenAIMessage{
		{Role: "developer", Content: "dev instructions"},
		{Role: "user", Content: "hi"},
	})
	if sys != "dev instructions" {
		t.Fatalf("developer debe ir a system: got %q", sys)
	}
	if len(rest) != 1 || rest[0].Role != "user" {
		t.Fatalf("developer no debe quedar en rest: %+v", rest)
	}
	sys2, rest2 := ExtractSystem([]api.OpenAIMessage{
		{Role: "system", Content: "S1"},
		{Role: "developer", Content: "D2"},
		{Role: "user", Content: "hi"},
	})
	if sys2 != "S1\nD2" {
		t.Fatalf("system+developer deben concatenar con salto de linea: got %q", sys2)
	}
	if len(rest2) != 1 || rest2[0].Role != "user" {
		t.Fatalf("rest inesperado: %+v", rest2)
	}
}

func TestConvertImages(t *testing.T) {
	dataURL := "data:image/jpeg;base64,QUJD"
	visionCases := []struct {
		name string
		part map[string]any
	}{
		{"image_url object", map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL, "detail": "high"}}},
		{"image_url string", map[string]any{"type": "image_url", "image_url": dataURL}},
		{"input_image string", map[string]any{"type": "input_image", "image_url": dataURL}},
		{"input_image url object", map[string]any{"type": "input_image", "image_url": map[string]any{"url": dataURL}}},
		{"image source base64", map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/jpeg", "data": "QUJD"}}},
		{"image data+mimeType", map[string]any{"type": "image", "data": "QUJD", "mimeType": "image/jpeg"}},
	}
	for _, tc := range visionCases {
		t.Run("vision/"+tc.name, func(t *testing.T) {
			msgs := ConvertMessages([]api.OpenAIMessage{{Role: "user", Content: []any{tc.part}}}, true)
			if len(msgs) != 1 || len(msgs[0].Content) != 1 {
				t.Fatalf("msgs=%+v", msgs)
			}
			part := msgs[0].Content[0]
			if part.Type != "image" || part.Image == nil || *part.Image != dataURL || part.MimeType == nil || *part.MimeType != "image/jpeg" {
				img, mime := "<nil>", "<nil>"
				if part.Image != nil {
					img = *part.Image
				}
				if part.MimeType != nil {
					mime = *part.MimeType
				}
				t.Fatalf("parte imagen inesperada: type=%q image=%q mimeType=%q part=%+v", part.Type, img, mime, part)
			}
			data, _ := json.Marshal(msgs)
			if strings.Contains(string(data), "[Image URL:") {
				t.Fatalf("data URL como texto: %s", data)
			}
		})
	}

	// No-vision: marcador corto sin base64 en ninguna parte.
	msgs := ConvertMessages([]api.OpenAIMessage{{Role: "user", Content: []any{
		map[string]any{"type": "text", "text": "look"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
	}}}, false)
	data, _ := json.Marshal(msgs)
	if strings.Contains(string(data), "data:image") || strings.Contains(string(data), "[Image URL:") {
		t.Fatalf("base64 filtrado en text-only: %s", data)
	}
	if len(msgs[0].Content) != 2 || msgs[0].Content[1].Type != "text" || msgs[0].Content[1].Text == nil || *msgs[0].Content[1].Text != textOnlyImageMarker {
		t.Fatalf("marcador text-only inesperado: %+v", msgs[0].Content)
	}

	// URL remota: marcador sin descarga, tambien en vision.
	msgs = ConvertMessages([]api.OpenAIMessage{{Role: "user", Content: []any{
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/pic.jpg"}},
	}}}, true)
	data, _ = json.Marshal(msgs)
	if strings.Contains(string(data), "example.com") || !strings.Contains(string(data), "remote image URL not forwarded") {
		t.Fatalf("remota inesperada: %s", data)
	}

	// Mixto texto+imagen conserva orden; solo-imagen vision no cae a vacio.
	msgs = ConvertMessages([]api.OpenAIMessage{{Role: "user", Content: []any{
		map[string]any{"type": "text", "text": "before"},
		map[string]any{"type": "image_url", "image_url": dataURL},
		map[string]any{"type": "text", "text": "after"},
	}}}, true)
	if len(msgs[0].Content) != 3 || msgs[0].Content[0].Text == nil || *msgs[0].Content[0].Text != "before" || msgs[0].Content[1].Type != "image" || msgs[0].Content[2].Text == nil || *msgs[0].Content[2].Text != "after" {
		t.Fatalf("orden mixto inesperado: %+v", msgs[0].Content)
	}
	msgs = ConvertMessages([]api.OpenAIMessage{{Role: "user", Content: []any{
		map[string]any{"type": "image_url", "image_url": dataURL},
	}}}, true)
	if len(msgs[0].Content) != 1 || msgs[0].Content[0].Type != "image" {
		t.Fatalf("solo-imagen vision no debe caer a emptyTextPart: %+v", msgs[0].Content)
	}
}

func TestVisionImageEndToEnd(t *testing.T) {
	var upBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(okNDJSON))
	}))
	t.Cleanup(srv.Close)
	p := NewProxy("")
	p.BaseURL = srv.URL
	p.APIKeyMode = APIKeyModeRequired
	payload := map[string]any{"model": "deepseek-v4.1-flash", "messages": []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "describe"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}},
	}}}, "stream": false}
	b, _ := json.Marshal(payload)
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer user_testkey123")
	rec := httptest.NewRecorder()
	p.HandleChatCompletions(rec, r)
	if rec.Code != 200 {
		t.Fatalf("got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(upBody), "\"type\":\"image\"") || !strings.Contains(string(upBody), "data:image/png;base64,iVBORw0KGgo=") || !strings.Contains(string(upBody), "\"mimeType\":\"image/png\"") {
		t.Fatalf("body upstream sin parte imagen estructurada: %s", upBody)
	}
	if strings.Contains(string(upBody), "[Image URL:") {
		t.Fatalf("data URL como texto en wire upstream: %s", upBody)
	}
}

func TestMapModel(t *testing.T) {
	cases := []struct{ in, want string }{
		{"deepseek-v4-pro", "deepseek/deepseek-v4-pro"},
		{"DeepSeek V4.1 Flash", "deepseek/deepseek-v4.1-flash"},
		{"deepseek-v41-flash", "deepseek/deepseek-v4.1-flash"},
		{"glm", "zai-org/GLM-5"},
		{"modelo-inexistente", "modelo-inexistente"},
		{"deepseek/deepseek-v4.1-flash", "deepseek/deepseek-v4.1-flash"},
	}
	for _, tc := range cases {
		if got := MapModel(tc.in); got != tc.want {
			t.Errorf("MapModel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeFinishReason(t *testing.T) {
	cases := []struct{ in, want string }{
		{"tool_calls", "tool_calls"}, {"tool-calls", "tool_calls"},
		{"length", "length"}, {"max_tokens", "length"},
		{"content_filter", "content_filter"}, {"otra", "stop"}, {"", "stop"},
	}
	for _, tc := range cases {
		if got := normalizeFinishReason(tc.in); got != tc.want {
			t.Errorf("normalizeFinishReason(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveTimezone(t *testing.T) {
	if resolveTimezone("Europe/Madrid") == nil || resolveTimezone("Europe/Madrid").String() != "Europe/Madrid" {
		t.Error("Europe/Madrid debe resolver a esa zona")
	}
	if resolveTimezone("+02:00").String() != "+02:00" {
		t.Errorf("offset fijo: got %q", resolveTimezone("+02:00"))
	}
	if resolveTimezone("bogus-zone") != resolveTimezone("") {
		t.Error("zona desconocida debe caer a Local igual que vacio")
	}
}

// --- handlers con upstream falso (httptest) ---

func fakeUpstream(t *testing.T, status int, ndjson string, capture *http.Request) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if capture != nil {
			*capture = *r
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(ndjson))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const okNDJSON = "{\"type\":\"text-delta\",\"text\":\"OK\"}\n" +
	"{\"type\":\"finish\",\"finishReason\":\"stop\",\"totalUsage\":{\"inputTokens\":10,\"outputTokens\":2,\"cachedInputTokens\":0,\"inputTokenDetails\":{\"cacheReadTokens\":7}}}\n"

const okNDJSONBothCache = "{\"type\":\"text-delta\",\"text\":\"OK\"}\n" +
	"{\"type\":\"finish\",\"finishReason\":\"stop\",\"totalUsage\":{\"inputTokens\":10,\"outputTokens\":2,\"cachedInputTokens\":5,\"inputTokenDetails\":{\"cacheReadTokens\":7}}}\n"

func TestHandleChatStreamAndNonStream(t *testing.T) {
	var upReq http.Request
	srv := fakeUpstream(t, 200, okNDJSON, &upReq)
	p := NewProxy("")
	p.BaseURL = srv.URL
	p.APIKeyMode = APIKeyModeRequired

	mkReq := func(stream bool) *http.Request {
		payload := map[string]any{"model": "deepseek-v4.1-flash", "messages": []any{map[string]any{"role": "user", "content": "hi"}}, "stream": stream}
		b, _ := json.Marshal(payload)
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer user_testkey123")
		return r
	}
	// Stream
	rec := httptest.NewRecorder()
	p.HandleChatCompletions(rec, mkReq(true))
	if rec.Code != 200 {
		t.Fatalf("stream: got %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "OK") || !strings.Contains(body, "[DONE]") || !strings.Contains(body, "\"cached_tokens\":7") {
		t.Fatalf("stream body inesperado: %s", body)
	}
	if upReq.Header.Get("User-Agent") != "cli" {
		t.Errorf("upstream UA = %q, want cli", upReq.Header.Get("User-Agent"))
	}
	if upReq.Header.Get("Authorization") != "Bearer user_testkey123" {
		t.Errorf("upstream auth no propagada: %q", upReq.Header.Get("Authorization"))
	}
	// Non-stream
	rec = httptest.NewRecorder()
	p.HandleChatCompletions(rec, mkReq(false))
	if rec.Code != 200 {
		t.Fatalf("non-stream: got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp api.OpenAIChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Choices) != 1 || resp.Choices[0].Message == nil || resp.Choices[0].Message.Content != "OK" {
		t.Fatalf("non-stream respuesta inesperada: %+v", resp)
	}
	if resp.Usage == nil || resp.Usage.PromptTokens != 10 || resp.Usage.PromptTokensDetails == nil || resp.Usage.PromptTokensDetails.CachedTokens != 7 {
		t.Fatalf("usage/caché mal convertidos: %+v", resp.Usage)
	}
	// Ambos campos de caché presentes: gana CachedInputTokens (5), nunca se suman (12).
	srv2 := fakeUpstream(t, 200, okNDJSONBothCache, nil)
	p.BaseURL = srv2.URL
	rec2 := httptest.NewRecorder()
	p.HandleChatCompletions(rec2, mkReq(false))
	var resp2 api.OpenAIChatResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Usage == nil || resp2.Usage.PromptTokensDetails == nil || resp2.Usage.PromptTokensDetails.CachedTokens != 5 {
		t.Fatalf("CachedInputTokens!=0 debe ganar sobre detalle: %+v", resp2.Usage)
	}
}

func TestHandleChatAuthRejections(t *testing.T) {
	p := NewProxy("")
	p.APIKeyMode = APIKeyModeRequired
	valid := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	cases := []struct {
		name   string
		body   string
		hdr    string
		method string
		want   int
	}{
		{"sin clave", valid, "", http.MethodPost, 401},
		{"placeholder", valid, "Bearer " + PlaceholderAPIKey, http.MethodPost, 401},
		{"formato invalido required", valid, "Bearer sk-fake", http.MethodPost, 401},
		{"json roto", `{oops`, "Bearer user_ok123456", http.MethodPost, 400},
		{"sin mensajes", `{"model":"m","messages":[]}`, "Bearer user_ok123456", http.MethodPost, 400},
		{"metodo GET", valid, "Bearer user_ok123456", http.MethodGet, 405},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/v1/chat/completions", strings.NewReader(tc.body))
			if tc.hdr != "" {
				r.Header.Set("Authorization", tc.hdr)
			}
			rec := httptest.NewRecorder()
			p.HandleChatCompletions(rec, r)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d; body=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestUpstreamRateLimitMapping(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantType   string
		wantRetry  string
	}{
		{"429 con Retry after 7s", 429, `{"error":{"message":"Too many requests. Retry after 7s."}}`, 429, "rate_limit_error", "7"},
		{"cuota excedida", 429, `{"error":{"message":"You exceeded your current quota, please check your plan"}}`, 429, "insufficient_quota", ""},
		{"insufficient_quota", 403, `{"error":{"code":"insufficient_quota"}}`, 429, "insufficient_quota", ""},
		{"500 generico sigue 502", 500, `{"error":{"message":"boom"}}`, 502, "api_error", ""},
		{"401 conserva passthrough", 401, `{"error":{"message":"rate limit exceeded"}}`, 401, "api_error", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeUpstream(t, tc.status, tc.body, nil)
			p := NewProxy("")
			p.BaseURL = srv.URL
			p.APIKeyMode = APIKeyModeRequired
			r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
			r.Header.Set("Authorization", "Bearer user_testkey123")
			rec := httptest.NewRecorder()
			p.HandleChatCompletions(rec, r)
			if rec.Code != tc.wantStatus {
				t.Fatalf("got %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != tc.wantRetry {
				t.Fatalf("Retry-After = %q, want %q", got, tc.wantRetry)
			}
			var e struct {
				Error struct {
					Type string `json:"type"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
				t.Fatal(err)
			}
			if e.Error.Type != tc.wantType {
				t.Fatalf("tipo = %q, want %q; body=%s", e.Error.Type, tc.wantType, rec.Body.String())
			}
		})
	}
}

func TestUpstreamErrorMapping(t *testing.T) {
	srv := fakeUpstream(t, 403, `{"error":{"message":"insufficient credits user_supersecretvalue"}}`, nil)
	p := NewProxy("")
	p.BaseURL = srv.URL
	p.APIKeyMode = APIKeyModeRequired
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}]}`))
	r.Header.Set("Authorization", "Bearer user_testkey123")
	rec := httptest.NewRecorder()
	p.HandleChatCompletions(rec, r)
	if rec.Code != 403 {
		t.Fatalf("upstream 403 debe propagar 403: got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "supersecretvalue") {
		t.Fatalf("cuerpo upstream sin redactar: %s", rec.Body.String())
	}
}

func TestHandleKeyCheckWithFakeUpstream(t *testing.T) {
	// 400 del upstream = clave aceptada (modelo de sonda inexistente).
	srv := fakeUpstream(t, 400, `{"error":"unsupported_model"}`, nil)
	p := NewProxy("")
	p.BaseURL = srv.URL
	p.APIKeyMode = APIKeyModeRequired
	r := httptest.NewRequest(http.MethodGet, "/v1/auth/check", nil)
	r.Header.Set("Authorization", "Bearer user_testkey123")
	rec := httptest.NewRecorder()
	p.HandleKeyCheck(rec, r)
	if rec.Code != 200 {
		t.Fatalf("got %d", rec.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["valid"] != true || out["source"] != "client" {
		t.Fatalf("check inesperado: %v", out)
	}
	if strings.Contains(rec.Body.String(), "user_testkey123") {
		t.Fatalf("check filtra la clave: %s", rec.Body.String())
	}
}

func TestCheckAPIKeyAgainstFakeUpstream(t *testing.T) {
	bad := fakeUpstream(t, 401, `{}`, nil)
	p := NewProxy("")
	p.BaseURL = bad.URL
	if err := p.CheckAPIKey(context.Background(), "user_whatever"); err == nil {
		t.Fatal("401 upstream debe ser error")
	}
	okSrv := fakeUpstream(t, 400, `{}`, nil)
	p.BaseURL = okSrv.URL
	if err := p.CheckAPIKey(context.Background(), "user_whatever"); err != nil {
		t.Fatalf("400 (modelo sonda) debe aceptarse: %v", err)
	}
}

func TestResponsesConversion(t *testing.T) {
	srv := fakeUpstream(t, 200, okNDJSON, nil)
	p := NewProxy("")
	p.BaseURL = srv.URL
	p.APIKeyMode = APIKeyModeRequired
	r := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"deepseek-v4.1-flash","instructions":"Be brief.","input":"hi","stream":false}`))
	r.Header.Set("Authorization", "Bearer user_testkey123")
	rec := httptest.NewRecorder()
	p.HandleResponses(rec, r)
	if rec.Code != 200 {
		t.Fatalf("got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp api.OpenAIChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Choices[0].Message.Content != "OK" {
		t.Fatalf("respuesta inesperada: %+v", resp.Choices)
	}
	// Tipos superiores no soportados (numero/objeto) -> 400 invalid_request_error.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"input numerico", `{"model":"m","input":42}`},
		{"input objeto", `{"model":"m","input":{"role":"user","content":"hi"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tc.body))
			r.Header.Set("Authorization", "Bearer user_testkey123")
			rec := httptest.NewRecorder()
			p.HandleResponses(rec, r)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("got %d body=%s, want 400", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "unsupported responses input type") {
				t.Fatalf("mensaje poco claro: %s", rec.Body.String())
			}
		})
	}
}

func TestTemplateHandler(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "tpl.jsonc")
	if err := os.WriteFile(f, []byte(`{"settings":{"apiKey":"user_real-secret-123"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMMANDCODE_OPENCODE_TEMPLATE", f)
	p := NewProxy("")
	rec := httptest.NewRecorder()
	p.HandleOpenCodeTemplate(rec, httptest.NewRequest(http.MethodGet, "/opencode-template.jsonc", nil))
	if rec.Code != 200 {
		t.Fatalf("got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "real-secret") || !strings.Contains(rec.Body.String(), PlaceholderAPIKey) {
		t.Fatalf("template debe forzar placeholder: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	p.HandleOpenCodeTemplate(rec, httptest.NewRequest(http.MethodPost, "/opencode-template.jsonc", nil))
	if rec.Code != 405 {
		t.Fatalf("POST debe ser 405: got %d", rec.Code)
	}
}

func TestUsageLogger(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.jsonl")
	lg, err := NewUsageLogger(path)
	if err != nil {
		t.Fatal(err)
	}
	lg.Write(UsageRecord{RequestID: "r1", Model: "m", Status: 200})
	var nilLogger *UsageLogger
	nilLogger.Write(UsageRecord{}) // no debe panicar
	if err := lg.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec UsageRecord
	if err := json.Unmarshal(bytes.TrimSpace(data), &rec); err != nil {
		t.Fatalf("jsonl invalida: %v (%s)", err, data)
	}
	if rec.RequestID != "r1" || rec.Timestamp == "" {
		t.Fatalf("record inesperado: %+v", rec)
	}
}

// Una linea NDJSON de 2 MiB (por encima del antiguo tope de 1 MiB) debe
// completarse intacta tanto en stream como en no-stream.
func TestLargeNDJSONLine(t *testing.T) {
	big := strings.Repeat("x", 2<<20)
	ndjson := "{\"type\":\"text-delta\",\"text\":\"" + big + "\"}\n" +
		"{\"type\":\"finish\",\"finishReason\":\"stop\",\"totalUsage\":{\"inputTokens\":10,\"outputTokens\":2}}\n"
	srv := fakeUpstream(t, 200, ndjson, nil)
	p := NewProxy("")
	p.BaseURL = srv.URL
	p.APIKeyMode = APIKeyModeRequired

	mkReq := func(stream bool) *http.Request {
		payload := map[string]any{"model": "deepseek-v4.1-flash", "messages": []any{map[string]any{"role": "user", "content": "hi"}}, "stream": stream}
		b, _ := json.Marshal(payload)
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer user_testkey123")
		return r
	}

	// No-stream: el contenido de 2 MiB llega intacto en un unico JSON.
	rec := httptest.NewRecorder()
	p.HandleChatCompletions(rec, mkReq(false))
	if rec.Code != 200 {
		t.Fatalf("no-stream: got %d", rec.Code)
	}
	var resp api.OpenAIChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("no-stream JSON invalido: %v", err)
	}
	content, _ := resp.Choices[0].Message.Content.(string)
	if len(resp.Choices) != 1 || resp.Choices[0].Message == nil || content != big {
		t.Fatalf("no-stream contenido no intacto (len=%d)", len(content))
	}

	// Stream: el delta de 2 MiB llega intacto dentro del SSE.
	rec = httptest.NewRecorder()
	p.HandleChatCompletions(rec, mkReq(true))
	if rec.Code != 200 {
		t.Fatalf("stream: got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), big) || !strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("stream contenido no intacto o sin DONE")
	}
}
