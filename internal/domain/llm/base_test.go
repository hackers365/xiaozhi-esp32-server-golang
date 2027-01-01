package llm

import (
	"testing"

	"xiaozhi-esp32-server-golang/constants"
)

func TestAtlasCloudProvider(t *testing.T) {
	if got := resolveDefaultBaseURL("atlascloud"); got != "https://api.atlascloud.ai/v1" {
		t.Fatalf("resolveDefaultBaseURL(atlascloud) = %q", got)
	}
	if got := resolveLLMType("atlascloud", map[string]interface{}{}); got != constants.LlmTypeOpenai {
		t.Fatalf("resolveLLMType(atlascloud) = %q, want %q", got, constants.LlmTypeOpenai)
	}
}
