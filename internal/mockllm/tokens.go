package mockllm

import "strings"

// CountTokens estimates the token count of a text as its whitespace-separated
// word count, which is close enough for mock usage accounting.
func CountTokens(text string) int {
	return len(strings.Fields(text))
}
