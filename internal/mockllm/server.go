package mockllm

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/llmapi"
)

// chunkDelay simulates token generation time in streaming mode.
const chunkDelay = 50 * time.Millisecond

// Server serves the mock OpenAI-compatible chat completions API.
type Server struct {
	service *Service
}

// NewServer creates a mock LLM server over a generation service.
func NewServer(service *Service) *Server {
	return &Server{service: service}
}

// Handler builds the HTTP handler of the mock server, including its minimal
// CORS policy.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()

	r.Use(cors)
	r.Post("/v1/chat/completions", s.handleChatCompletions)

	return r
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		respondError(w, http.StatusUnauthorized, "Missing or invalid authorization header")
		return
	}

	var req llmapi.ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}

	content := s.service.GenerateResponse(req.Messages)
	if req.Stream {
		s.writeStreamingResponse(w, &req, content)
		return
	}
	s.writeCompletion(w, &req, content)
}

// writeCompletion answers a non-streaming completion request.
func (s *Server) writeCompletion(w http.ResponseWriter, req *llmapi.ChatRequest, content string) {
	promptTokens, completionTokens, totalTokens := s.service.CalculateTokens(req.Messages, content)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(llmapi.ChatCompletion{
		ID:      newCompletionID(),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   req.Model,
		Choices: []llmapi.ChatCompletionChoice{
			{
				Index: 0,
				Message: llmapi.ChatCompletionMessage{
					Role:    "assistant",
					Content: content,
				},
				FinishReason: "stop",
			},
		},
		Usage: llmapi.Usage{
			PromptTokens:     promptTokens,
			CompletionTokens: completionTokens,
			TotalTokens:      totalTokens,
		},
	})
}

// writeStreamingResponse emits word-by-word SSE chunks followed by a final
// stop chunk, an optional usage chunk (when include_usage was requested) and
// the [DONE] sentinel.
func (s *Server) writeStreamingResponse(w http.ResponseWriter, req *llmapi.ChatRequest, content string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		respondError(w, http.StatusInternalServerError, "Streaming not supported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	chunkID := newCompletionID()
	now := func() int64 { return time.Now().Unix() }

	writeChunk := func(chunk llmapi.ChatCompletionChunk) bool {
		data, err := json.Marshal(chunk)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	contentPtr := func(v string) *string { return &v }

	for i, word := range strings.Fields(content) {
		var role *string
		if i == 0 {
			role = contentPtr("assistant")
		}
		chunk := llmapi.ChatCompletionChunk{
			ID:      chunkID,
			Object:  "chat.completion.chunk",
			Created: now(),
			Model:   req.Model,
			Choices: []llmapi.ChatCompletionChunkChoice{
				{
					Index: 0,
					Delta: llmapi.ChatCompletionChunkDelta{
						Role:    role,
						Content: contentPtr(joinWord(i, word)),
					},
				},
			},
		}
		if !writeChunk(chunk) {
			return
		}
		time.Sleep(chunkDelay)
	}

	stopReason := "stop"
	finalChunk := llmapi.ChatCompletionChunk{
		ID:      chunkID,
		Object:  "chat.completion.chunk",
		Created: now(),
		Model:   req.Model,
		Choices: []llmapi.ChatCompletionChunkChoice{
			{Index: 0, FinishReason: &stopReason},
		},
	}
	if !writeChunk(finalChunk) {
		return
	}

	if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
		promptTokens, completionTokens, totalTokens := s.service.CalculateTokens(req.Messages, content)
		usageChunk := llmapi.ChatCompletionChunk{
			ID:      chunkID,
			Object:  "chat.completion.chunk",
			Created: now(),
			Model:   req.Model,
			Choices: []llmapi.ChatCompletionChunkChoice{},
			Usage: &llmapi.Usage{
				PromptTokens:     promptTokens,
				CompletionTokens: completionTokens,
				TotalTokens:      totalTokens,
			},
		}
		if !writeChunk(usageChunk) {
			return
		}
	}

	fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
}

// joinWord prefixes every word but the first with a space, matching how the
// original mock server split words into deltas.
func joinWord(index int, word string) string {
	if index == 0 {
		return word
	}
	return " " + word
}

func newCompletionID() string {
	return "chatcmpl-" + uuid.NewString()[:29]
}

func respondError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
