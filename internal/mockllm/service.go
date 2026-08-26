// Package mockllm is an OpenAI-compatible mock chat-completions backend,
// integrated from the standalone mock-llm-server project. It returns
// Lorem-Ipsum text with a randomized token count in a configurable range so
// the gateway can be exercised end to end without real model credentials.
package mockllm

import (
	"math/rand"
	"strings"
	"time"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/llmapi"
)

// Service generates mock completions within a token budget.
type Service struct {
	minTokens int
	maxTokens int
	rng       *rand.Rand
}

// NewService creates a mock LLM service that produces responses of roughly
// minTokens..maxTokens tokens (measured as whitespace-separated words).
func NewService(minTokens, maxTokens int) *Service {
	if minTokens <= 0 {
		minTokens = 50
	}
	if maxTokens <= minTokens {
		maxTokens = minTokens + 50
	}
	return &Service{
		minTokens: minTokens,
		maxTokens: maxTokens,
		rng:       rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// GenerateResponse produces a random Lorem-Ipsum completion for a request.
func (s *Service) GenerateResponse(messages []llmapi.Message) string {
	target := s.minTokens + s.rng.Intn(s.maxTokens-s.minTokens+1)
	return s.generateLoremIpsum(target)
}

// CalculateTokens returns prompt, completion and total token counts for a
// request/response pair.
func (s *Service) CalculateTokens(messages []llmapi.Message, response string) (promptTokens, completionTokens, totalTokens int) {
	for _, msg := range messages {
		promptTokens += CountTokens(msg.Content)
	}
	completionTokens = CountTokens(response)
	return promptTokens, completionTokens, promptTokens + completionTokens
}

// loremWords is the vocabulary mock completions are sampled from.
var loremWords = []string{
	"lorem", "ipsum", "dolor", "sit", "amet", "consectetur", "adipiscing", "elit",
	"sed", "do", "eiusmod", "tempor", "incididunt", "ut", "labore", "et", "dolore",
	"magna", "aliqua", "enim", "ad", "minim", "veniam", "quis", "nostrud",
	"exercitation", "ullamco", "laboris", "nisi", "aliquip", "ex", "ea", "commodo",
	"consequat", "duis", "aute", "irure", "in", "reprehenderit", "voluptate",
	"velit", "esse", "cillum", "fugiat", "nulla", "pariatur", "excepteur", "sint",
	"occaecat", "cupidatat", "non", "proident", "sunt", "culpa", "qui", "officia",
	"deserunt", "mollit", "anim", "id", "est", "laborum", "at", "vero", "eos",
	"accusamus", "accusantium", "doloremque", "laudantium", "totam", "rem", "aperiam",
	"eaque", "ipsa", "quae", "ab", "illo", "inventore", "veritatis", "et", "quasi",
	"architecto", "beatae", "vitae", "dicta", "sunt", "explicabo", "nemo", "ipsam",
	"voluptatem", "quia", "voluptas", "aspernatur", "aut", "odit", "fugit", "sed",
	"consequuntur", "magni", "dolores", "ratione", "sequi", "nesciunt", "neque",
	"porro", "quisquam", "dolorem", "adipisci", "numquam", "eius", "modi", "tempora",
	"incidunt", "magnam", "quaerat", "voluptatem", "enim", "minima", "veniam",
	"nostrum", "exercitationem", "corporis", "suscipit", "laboriosam", "aliquid",
	"commodi", "consequatur", "quis", "autem", "vel", "illum", "dolore", "eum",
	"iure", "reprehenderit", "qui", "blanditiis", "praesentium", "voluptatum",
	"deleniti", "atque", "corrupti", "quos", "dignissimos", "ducimus", "odio",
}

// generateLoremIpsum assembles sampled words into sentences until the target
// token count is reached.
func (s *Service) generateLoremIpsum(targetTokens int) string {
	var words []string
	for len(words) < targetTokens {
		words = append(words, loremWords[s.rng.Intn(len(loremWords))])
	}

	var sentences []string
	var currentSentence []string

	for i, word := range words {
		currentSentence = append(currentSentence, word)

		length := len(currentSentence)
		endSentence := (length >= 8 && s.rng.Float64() < 0.15) || length >= 25 || i == len(words)-1
		if endSentence {
			currentSentence[0] = capitalize(currentSentence[0])
			sentences = append(sentences, strings.Join(currentSentence, " ")+".")
			currentSentence = nil
		}
	}
	return strings.Join(sentences, " ")
}

func capitalize(word string) string {
	if word == "" {
		return word
	}
	return strings.ToUpper(word[:1]) + word[1:]
}
