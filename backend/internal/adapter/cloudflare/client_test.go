package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Amirh2006/Oryn/backend/internal/config"
	"github.com/Amirh2006/Oryn/backend/internal/platform/resilience"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelRouter(t *testing.T) {
	cfg := config.CloudflareConfig{
		MainModel:  "@cf/meta/llama-3.1-70b-instruct",
		LightModel: "@cf/meta/llama-3.1-8b-instruct",
	}

	router := NewModelRouter(cfg)

	main, err := router.GetModelName(ModelRoleMain)
	require.NoError(t, err)
	assert.Equal(t, "@cf/meta/llama-3.1-70b-instruct", main)

	light, err := router.GetModelName(ModelRoleLightweight)
	require.NoError(t, err)
	assert.Equal(t, "@cf/meta/llama-3.1-8b-instruct", light)

	// Register 3rd tier Advanced model without refactoring
	router.RegisterModel(ModelRoleAdvanced, "@cf/meta/llama-3.3-70b-instruct-fp8-fast")
	adv, err := router.GetModelName(ModelRoleAdvanced)
	require.NoError(t, err)
	assert.Equal(t, "@cf/meta/llama-3.3-70b-instruct-fp8-fast", adv)
}

func TestCloudflareClient_Generate_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer test-api-token", r.Header.Get("Authorization"))

		resp := cfRunEnvelope{
			Success: true,
			Result: json.RawMessage(`{
				"response": "Hello! I am Oryn AI.",
				"tool_calls": [
					{
						"name": "search_movies",
						"arguments": "{\"query\":\"Inception\"}"
					}
				]
			}`),
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	cb := resilience.NewCircuitBreaker(resilience.CircuitBreakerConfig{
		MaxFailures:       3,
		ResetTimeout:      1 * time.Second,
		HalfOpenSuccesses: 1,
	})

	router := NewModelRouter(config.CloudflareConfig{
		MainModel: "test-model",
	})

	client := NewClient(config.CloudflareConfig{
		AccountID: "test-account",
		APIToken:  "test-api-token",
	}, cb, router)
	client.baseURL = server.URL

	resp, err := client.Generate(context.Background(), ModelRoleMain, &ChatRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "Hello"},
		},
	})

	require.NoError(t, err)
	assert.Equal(t, "Hello! I am Oryn AI.", resp.Response)
	require.Len(t, resp.ToolCalls, 1)
	assert.Equal(t, "search_movies", resp.ToolCalls[0].Name)
}
