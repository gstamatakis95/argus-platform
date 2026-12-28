// A test of Bedrock in the platform: a model call through core's gateway reaches the address in the settings.

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBedrockAnswers sends a model call along a route that names bedrock, to a stand-in for AWS.
func TestBedrockAnswers(t *testing.T) {
	var path, signed string
	aws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, signed = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"output":{"message":{"role":"assistant","content":[{"text":"Hello"}]}},
			"stopReason":"end_turn","usage":{"inputTokens":100000,"outputTokens":0,"totalTokens":100000}}`)
	}))
	t.Cleanup(aws.Close)
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDEXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	p := launch(t, "bedrock", "{region: eu-central-1, model_prefix: eu.anthropic., url: \""+aws.URL+"\"}",
		"models", "{routes: {generate: [bedrock]}, prices: {claude-haiku-5-5: [30, 50]}}")
	code, got := p.as("ada", "POST", "/argus.llmgateway.v1.LLMGatewayService/Generate", map[string]any{
		"model": map[string]any{"model": "fast"}, "maxTokens": 100,
		"messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"text": "Hi"}}}}})
	usage, _ := got["usage"].(map[string]any)
	if code != http.StatusOK || got["provider"] != "bedrock" || usage["costUsd"] != 3.0 {
		t.Fatalf("%d %v", code, got)
	}
	if path != "/model/eu.anthropic.claude-haiku-5-5/converse" || !strings.Contains(signed, "/eu-central-1/bedrock/") {
		t.Errorf("asked %s, signed %q", path, signed)
	}
}
