package proxy

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dev2k6/command-code-proxy-server/internal/api"
)

// imageRef is an extracted client image: a data URL (mime+base64) or a
// remote http(s) URL that must never be fetched.
type imageRef struct {
	mime   string // data-URL mime, or "" for remote/unknown
	data   string // base64 payload without the data: prefix
	remote string // non-empty for http(s) URLs
}

const textOnlyImageMarker = "[image omitted: the active model is text-only]"
const remoteImageMarker = "[Image omitted: remote image URL not forwarded]"

// extractImageRef pulls mime+data out of an image_url/input_image/image
// part in any of its client shapes.
func extractImageRef(part map[string]any) imageRef {
	switch v := part["image_url"].(type) {
	case string:
		return classifyImageURL(v)
	case map[string]any:
		if url, ok := v["url"].(string); ok && url != "" {
			return classifyImageURL(url)
		}
	}
	if url, ok := part["url"].(string); ok && url != "" {
		return classifyImageURL(url)
	}
	if s, ok := part["image"].(string); ok && s != "" {
		return classifyImageURL(s)
	}
	if src, ok := part["source"].(map[string]any); ok {
		mime, _ := src["media_type"].(string)
		if mime == "" {
			mime, _ = src["mediaType"].(string)
		}
		data, _ := src["data"].(string)
		return imageRef{mime: mime, data: data}
	}
	data, _ := part["data"].(string)
	mime, _ := part["mimeType"].(string)
	if mime == "" {
		mime, _ = part["media_type"].(string)
	}
	return imageRef{mime: mime, data: data}
}

// classifyImageURL splits a data URL into mime+payload, flags remote
// http(s) URLs, and treats anything else as bare base64 data.
func classifyImageURL(raw string) imageRef {
	if strings.HasPrefix(raw, "data:") {
		rest := strings.TrimPrefix(raw, "data:")
		mime, data, _ := strings.Cut(rest, ";base64,")
		return imageRef{mime: mime, data: data}
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return imageRef{remote: raw}
	}
	return imageRef{data: raw}
}

// imageToPart converts one extracted image for a message part: a
// structured upstream image part only for vision models; otherwise a
// short marker without base64 (remote URLs are never forwarded).
func imageToPart(ref imageRef, vision bool) api.CCContentPart {
	if ref.remote != "" {
		return api.CCContentPart{Type: "text", Text: strPtr(remoteImageMarker)}
	}
	if !vision || ref.data == "" {
		return api.CCContentPart{Type: "text", Text: strPtr(textOnlyImageMarker)}
	}
	mime := ref.mime
	if mime == "" {
		mime = "image/png"
	}
	dataURL := "data:" + mime + ";base64," + ref.data
	return api.CCContentPart{Type: "image", Image: &dataURL, MimeType: &mime}
}

// imageStringMarker renders an image for string-only contexts
// (system/developer, tool results): mime and approximate size, never
// the data URL itself.
func imageStringMarker(ref imageRef) string {
	if ref.remote != "" {
		return remoteImageMarker
	}
	mime := ref.mime
	if mime == "" {
		mime = "image/png"
	}
	return fmt.Sprintf("[%s omitted: %s, ~%d KiB]", "image", mime, len(ref.data)*3/4/1024)
}

// Convert OpenAI messages to CommandCode format
func ConvertMessages(openAIMsgs []api.OpenAIMessage, vision bool) []api.CCMessage {
	var ccMsgs []api.CCMessage
	toolNames := map[string]string{}

	for _, m := range openAIMsgs {
		for _, tc := range m.ToolCalls {
			if tc.ID != "" && tc.Function.Name != "" {
				toolNames[tc.ID] = tc.Function.Name
			}
		}

		if m.Role == "tool" {
			toolName := m.Name
			if toolName == "" {
				toolName = toolNames[m.ToolCallID]
			}
			if toolName == "" {
				toolName = "unknown"
			}
			contentStr := contentToString(m.Content)
			outputType := "text"
			if strings.HasPrefix(contentStr, "Error:") {
				outputType = "error-text"
			}
			ccMsgs = append(ccMsgs, api.CCMessage{
				Role: "tool",
				Content: []api.CCContentPart{{
					Type:       "tool-result",
					ToolCallID: strPtr(m.ToolCallID),
					ToolName:   strPtr(toolName),
					Output: &api.CCToolOutput{
						Type:  outputType,
						Value: contentStr,
					},
				}},
			})
			continue
		}

		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			var contentParts []api.CCContentPart
			if m.Content != nil && m.Content != "" {
				contentParts = parseContent(m.Content, toolNames, vision)
			}
			addedTools := map[string]bool{}
			for _, part := range contentParts {
				if part.Type == "tool-call" && part.ToolCallID != nil {
					addedTools[*part.ToolCallID] = true
				}
			}
			for _, tc := range m.ToolCalls {
				if addedTools[tc.ID] {
					continue
				}
				contentParts = append(contentParts, api.CCContentPart{
					Type:       "tool-call",
					ToolCallID: strPtr(tc.ID),
					ToolName:   strPtr(tc.Function.Name),
					Input:      parseToolInput(tc.Function.Arguments),
				})
				addedTools[tc.ID] = true
			}
			contentParts = ensureNonEmptyContent(contentParts)
			ccMsgs = append(ccMsgs, api.CCMessage{Role: m.Role, Content: contentParts})
			continue
		}

		ccMsgs = append(ccMsgs, api.CCMessage{Role: m.Role, Content: parseContent(m.Content, toolNames, vision)})
	}
	return ccMsgs
}

func ConvertTools(openAITools []any) []any {
	if len(openAITools) == 0 {
		return []any{}
	}

	tools := make([]any, 0, len(openAITools))
	for _, tool := range openAITools {
		toolMap, ok := tool.(map[string]any)
		if !ok {
			continue
		}

		toolType, _ := toolMap["type"].(string)
		if toolType != "function" {
			tools = append(tools, toolMap)
			continue
		}

		fn, ok := toolMap["function"].(map[string]any)
		if !ok {
			continue
		}

		name, _ := fn["name"].(string)
		if name == "" {
			continue
		}

		inputSchema, ok := fn["parameters"].(map[string]any)
		if !ok || inputSchema == nil {
			inputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
		}

		ccTool := map[string]any{"name": name, "input_schema": inputSchema}
		if description, ok := fn["description"].(string); ok && description != "" {
			ccTool["description"] = description
		}
		tools = append(tools, ccTool)
	}

	return tools
}

func parseToolInput(arguments string) any {
	if arguments == "" {
		return map[string]any{}
	}
	var input any
	if err := json.Unmarshal([]byte(arguments), &input); err != nil {
		return map[string]any{"arguments": arguments}
	}
	return input
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func contentToString(content interface{}) string {
	switch v := content.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, part := range v {
			if partMap, ok := part.(map[string]any); ok {
				text := contentPartToString(partMap)
				if text != "" {
					b.WriteString(text)
				}
			}
		}
		return b.String()
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(data)
	}
}

func contentPartToString(content any) string {
	switch v := content.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				b.WriteString(contentPartToString(m))
			}
		}
		return b.String()
	case map[string]any:
		for _, key := range []string{"text", "content", "output_text", "input_text", "refusal", "thinking", "redacted_thinking"} {
			if text, ok := v[key].(string); ok {
				return text
			}
		}
		if typ, _ := v["type"].(string); typ == "image_url" || typ == "input_image" || typ == "image" {
			return imageStringMarker(extractImageRef(v))
		}
		data, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(data)
	default:
		return fmt.Sprint(v)
	}
}

// emptyTextPart is the single empty text part used instead of a nil
// content slice, so history never serializes as content:null upstream.
func emptyTextPart() []api.CCContentPart {
	empty := ""
	return []api.CCContentPart{{Type: "text", Text: &empty}}
}

// ensureNonEmptyContent guarantees a converted message never carries a nil
// content slice (which would serialize as content:null) while leaving
// tool-call-only messages untouched.
func ensureNonEmptyContent(parts []api.CCContentPart) []api.CCContentPart {
	if len(parts) == 0 {
		return emptyTextPart()
	}
	return parts
}

func parseContent(content interface{}, toolNames map[string]string, vision bool) []api.CCContentPart {
	switch v := content.(type) {
	case nil:
		return emptyTextPart()
	case string:
		if v == "" {
			return emptyTextPart()
		}
		return []api.CCContentPart{{Type: "text", Text: strPtr(v)}}
	case []any:
		var parts []api.CCContentPart
		for _, part := range v {
			partMap, ok := part.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := partMap["type"].(string)
			switch typ {
			case "text", "input_text", "output_text", "refusal", "thinking", "redacted_thinking", "reasoning", "document", "search_result":
				if text := contentPartToString(partMap); text != "" {
					parts = append(parts, api.CCContentPart{Type: "text", Text: strPtr(text)})
				}
			case "image_url", "input_image", "image":
				parts = append(parts, imageToPart(extractImageRef(partMap), vision))
			case "tool_use", "tool-call":
				id, _ := partMap["id"].(string)
				if id == "" {
					id, _ = partMap["toolCallId"].(string)
				}
				if id == "" {
					id, _ = partMap["tool_use_id"].(string)
				}
				name, _ := partMap["name"].(string)
				if name == "" {
					name, _ = partMap["toolName"].(string)
				}
				if id != "" && name != "" {
					toolNames[id] = name
				}
				input := partMap["input"]
				if input == nil {
					input = partMap["arguments"]
				}
				parts = append(parts, api.CCContentPart{
					Type:       "tool-call",
					ToolCallID: strPtr(id),
					ToolName:   strPtr(name),
					Input:      input,
				})
			case "tool_result", "tool-result":
				toolID, _ := partMap["tool_use_id"].(string)
				if toolID == "" {
					toolID, _ = partMap["toolCallId"].(string)
				}
				toolName, _ := partMap["toolName"].(string)
				if toolName == "" {
					toolName = toolNames[toolID]
				}
				if toolName == "" {
					toolName = "unknown"
				}
				contentVal := contentPartToString(partMap["content"])
				if contentVal == "" {
					contentVal = contentPartToString(partMap["output"])
				}
				outputType := "text"
				if strings.HasPrefix(contentVal, "Error:") {
					outputType = "error-text"
				}
				parts = append(parts, api.CCContentPart{
					Type:       "tool-result",
					ToolCallID: strPtr(toolID),
					ToolName:   strPtr(toolName),
					Output: &api.CCToolOutput{
						Type:  outputType,
						Value: contentVal,
					},
				})
			}
		}
		if len(parts) == 0 {
			return emptyTextPart()
		}
		return parts
	default:
		if text := contentToString(v); text != "" {
			return []api.CCContentPart{{Type: "text", Text: strPtr(text)}}
		}
		return emptyTextPart()
	}
}

// Extract system message and remaining messages
func ExtractSystem(msgs []api.OpenAIMessage) (string, []api.OpenAIMessage) {
	var system strings.Builder
	var rest []api.OpenAIMessage
	for _, m := range msgs {
		if m.Role == "system" || m.Role == "developer" {
			if system.Len() > 0 {
				system.WriteString("\n")
			}
			system.WriteString(contentToString(m.Content))
		} else {
			rest = append(rest, m)
		}
	}
	return system.String(), rest
}
