package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func strp(s string) *string { return &s }

func TestCCRequestBodyWire(t *testing.T) {
	body := CCRequestBody{
		Config: CCConfig{WorkingDir: ".", Date: "2026-12-25", Environment: "cli", Structure: []string{}, MainBranch: "main", RecentCommits: []string{}},
		Params: CCChatParams{
			Model:    "deepseek/deepseek-v4.1-flash",
			Messages: []CCMessage{{Role: "user", Content: []CCContentPart{{Type: "text", Text: strp("hi")}}}},
			Tools:    []any{}, System: "", MaxTokens: 64000, Temperature: 0.3, Stream: true,
		},
		ThreadID: "tid-1",
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"threadId":"tid-1"`, `"max_tokens":64000`, `"stream":true`, `"environment":"cli"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("marshal CCRequestBody falta %s en %s", want, raw)
		}
	}
	// omitempty: Text nil no debe aparecer; Text presente sí.
	raw2, _ := json.Marshal(CCContentPart{Type: "tool-call", ToolCallID: strp("c1")})
	if strings.Contains(string(raw2), `"text"`) {
		t.Errorf("Text nil no omitido: %s", raw2)
	}
	if !strings.Contains(string(raw2), `"toolCallId":"c1"`) {
		t.Errorf("toolCallId ausente: %s", raw2)
	}
}

func TestOpenAIRequestDecode(t *testing.T) {
	var req OpenAIChatRequest
	in := `{"model":"deepseek-v4-pro","messages":[{"role":"user","content":"hi"}],"stream":false,"max_tokens":10,"max_completion_tokens":20}`
	if err := json.Unmarshal([]byte(in), &req); err != nil {
		t.Fatal(err)
	}
	if req.Model != "deepseek-v4-pro" || req.MaxTokens == nil || *req.MaxTokens != 10 || req.MaxCompletionTokens == nil || *req.MaxCompletionTokens != 20 {
		t.Fatalf("decode inesperado: %+v", req)
	}
	if len(req.Messages) != 1 || req.Messages[0].Content != "hi" {
		t.Fatalf("content como string no preservado: %+v", req.Messages)
	}
}

func TestCCStreamEventDecode(t *testing.T) {
	cases := []struct {
		name string
		in   string
		ok   func(CCStreamEvent) bool
	}{
		{"text-delta", `{"type":"text-delta","text":"OK"}`, func(e CCStreamEvent) bool { return e.Type == "text-delta" && e.Text == "OK" }},
		{"finish con usage", `{"type":"finish","totalUsage":{"inputTokens":10,"outputTokens":2,"cachedInputTokens":8}}`, func(e CCStreamEvent) bool {
			return e.TotalUsage != nil && e.TotalUsage.InputTokens == 10 && e.TotalUsage.CachedInputTokens == 8
		}},
		{"error con statusCode", `{"type":"error","error":{"message":"boom","statusCode":429}}`, func(e CCStreamEvent) bool {
			return e.Error != nil && e.Error.Message == "boom" && e.Error.StatusCode != nil && *e.Error.StatusCode == 429
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var e CCStreamEvent
			if err := json.Unmarshal([]byte(tc.in), &e); err != nil {
				t.Fatal(err)
			}
			if !tc.ok(e) {
				t.Fatalf("evento inesperado: %+v", e)
			}
		})
	}
}

func TestModelListWire(t *testing.T) {
	raw, err := json.Marshal(OpenAIModelList{Object: "list", Data: []OpenAIModel{{ID: "m1", Object: "model", OwnedBy: "deepseek", ContextLength: 1000, MaxOutputTokens: 200000}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"object":"list"`, `"id":"m1"`, `"max_output_tokens":200000`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("falta %s en %s", want, raw)
		}
	}
}
