package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Amirh2006/Oryn/backend/internal/adapter/cloudflare"
	"github.com/Amirh2006/Oryn/backend/internal/config"
	"github.com/Amirh2006/Oryn/backend/internal/platform/ai/tools"
	"github.com/Amirh2006/Oryn/backend/internal/platform/resilience"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockTool struct {
	called int32
}

func (m *mockTool) Name() string        { return "search_movies" }
func (m *mockTool) Description() string { return "Search movies" }
func (m *mockTool) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object"}
}
func (m *mockTool) Execute(ctx context.Context, userID string, raw json.RawMessage) (interface{}, error) {
	atomic.AddInt32(&m.called, 1)
	return map[string]interface{}{
		"movies": []map[string]string{
			{"title": "Interstellar", "year": "2014", "rating": "8.7"},
		},
	}, nil
}

func TestAgent_ReActLoop_WithToolCalling(t *testing.T) {
	var step int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		currentStep := atomic.AddInt32(&step, 1)
		var result json.RawMessage

		if currentStep == 1 {
			// First call: model decides to invoke tool
			result = json.RawMessage(`{
				"response": "Let me look up Interstellar for you.",
				"tool_calls": [
					{
						"name": "search_movies",
						"arguments": "{\"query\":\"Interstellar\"}"
					}
				]
			}`)
		} else {
			// Second call: model synthesizes final answer
			result = json.RawMessage(`{
				"response": "Interstellar (2014) is a masterpiece rated 8.7."
			}`)
		}

		resp := struct {
			Success bool            `json:"success"`
			Result  json.RawMessage `json:"result"`
		}{
			Success: true,
			Result:  result,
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

	router := cloudflare.NewModelRouter(config.CloudflareConfig{MainModel: "test-model"})
	cfClient := cloudflare.NewClient(config.CloudflareConfig{
		AccountID: "test-acc",
		APIToken:  "test-tok",
	}, cb, router)
	cfClient.SetBaseURL(server.URL)

	reg := tools.NewRegistry()
	tTool := &mockTool{}
	reg.Register(tTool)

	ag := NewAgent(cfClient, reg)

	var events []AgentEvent
	res, err := ag.Run(context.Background(), &AgentRequest{
		UserID:     "user-1",
		UserPrompt: "Tell me about Interstellar",
		Callback: func(event AgentEvent) {
			events = append(events, event)
		},
	})

	require.NoError(t, err)
	assert.Equal(t, "Interstellar (2014) is a masterpiece rated 8.7.", res.FinalResponse)
	assert.Equal(t, int32(1), atomic.LoadInt32(&tTool.called))
	assert.True(t, len(events) >= 3) // tool_call, tool_result, chunk/done
}
