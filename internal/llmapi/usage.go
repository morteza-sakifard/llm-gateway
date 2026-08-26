package llmapi

import (
	"encoding/json"
	"fmt"
	"strings"
)

// sseDataPrefix is the server-sent-event prefix used by OpenAI-compatible
// streaming responses.
const sseDataPrefix = "data: "

// ParseUsage extracts prompt/completion token counts from a non-streaming
// chat completion response body.
func ParseUsage(body []byte) (promptTokens, completionTokens int, err error) {
	var completion ChatCompletion
	if err := json.Unmarshal(body, &completion); err != nil {
		return 0, 0, fmt.Errorf("failed to parse completion response: %w", err)
	}
	return completion.Usage.PromptTokens, completion.Usage.CompletionTokens, nil
}

// ParseStreamUsage extracts token counts from one SSE line of a streaming
// response. found reports whether the chunk carried usage information (the
// final usage chunk, emitted when include_usage was requested upstream).
func ParseStreamUsage(line string) (promptTokens, completionTokens int, found bool, err error) {
	payload := strings.TrimPrefix(line, sseDataPrefix)
	if payload == "[DONE]" {
		return 0, 0, false, nil
	}

	var chunk ChatCompletionChunk
	if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
		return 0, 0, false, fmt.Errorf("failed to parse stream chunk: %w", err)
	}

	if chunk.Usage == nil || chunk.Usage.TotalTokens == 0 {
		return 0, 0, false, nil
	}
	return chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens, true, nil
}
