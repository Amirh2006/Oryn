package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/Amirh2006/Oryn/backend/internal/config"
	"github.com/Amirh2006/Oryn/backend/internal/domain"
	"github.com/Amirh2006/Oryn/backend/internal/platform/resilience"
)

const (
	defaultBaseURL  = "https://api.cloudflare.com/client/v4/accounts"
	defaultMaxRetry = 3
)

// ChatMessage represents a prompt message sent to the Cloudflare model
type ChatMessage struct {
	Role       string            `json:"role"` // system, user, assistant, tool
	Content    string            `json:"content"`
	Name       string            `json:"name,omitempty"`
	ToolCalls  []RawToolCall     `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
}

// ToolDefinition describes a callable tool in OpenAI / JSON schema format
type ToolDefinition struct {
	Type     string         `json:"type"` // "function"
	Function FunctionSchema `json:"function"`
}

type FunctionSchema struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}

// RawToolCall describes a tool call returned by the model
type RawToolCall struct {
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Name     string           `json:"name,omitempty"`
	Function *FunctionCall    `json:"function,omitempty"`
	ArgsRaw  *json.RawMessage `json:"arguments,omitempty"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ChatRequest holds payload for Cloudflare Workers AI execution
type ChatRequest struct {
	Messages    []ChatMessage    `json:"messages"`
	Tools       []ToolDefinition `json:"tools,omitempty"`
	Stream      bool             `json:"stream,omitempty"`
	MaxTokens   int              `json:"max_tokens,omitempty"`
	Temperature float64          `json:"temperature,omitempty"`
}

// ChatResponse holds parsed response from Cloudflare Workers AI
type ChatResponse struct {
	Response  string
	ToolCalls []RawToolCall
	RawJSON   json.RawMessage
}

type cfRunEnvelope struct {
	Success  bool            `json:"success"`
	Errors   []cfError       `json:"errors"`
	Messages []string        `json:"messages"`
	Result   json.RawMessage `json:"result"`
}

type cfError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Client is a resilient Cloudflare Workers AI REST client
type Client struct {
	accountID      string
	apiToken       string
	baseURL        string
	httpClient     *http.Client
	circuitBreaker *resilience.CircuitBreaker
	Router         ModelRouter
}

// SetBaseURL overrides the base URL (primarily for testing and mock servers)
func (c *Client) SetBaseURL(url string) {
	c.baseURL = url
}

func NewClient(cfg config.CloudflareConfig, cb *resilience.CircuitBreaker, router ModelRouter) *Client {
	return &Client{
		accountID:      cfg.AccountID,
		apiToken:       cfg.APIToken,
		baseURL:        defaultBaseURL,
		circuitBreaker: cb,
		Router:         router,
		httpClient: &http.Client{
			Timeout: 45 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        50,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     60 * time.Second,
			},
		},
	}
}

// Generate executes a chat completion request using the assigned model tier
func (c *Client) Generate(ctx context.Context, role ModelRole, req *ChatRequest) (*ChatResponse, error) {
	modelName, err := c.Router.GetModelName(role)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/%s/ai/run/%s", c.baseURL, c.accountID, modelName)

	var lastErr error
	for attempt := 0; attempt < defaultMaxRetry; attempt++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		// Execute through circuit breaker
		var resp *ChatResponse
		cbErr := c.circuitBreaker.Execute(func() error {
			var execErr error
			resp, execErr = c.doPost(ctx, endpoint, req)
			return execErr
		})

		if cbErr == nil {
			return resp, nil
		}

		lastErr = cbErr
		slog.Warn("Cloudflare AI request failed",
			slog.Int("attempt", attempt+1),
			slog.String("model", modelName),
			slog.String("error", cbErr.Error()),
		)

		if errors.Is(cbErr, resilience.ErrCircuitOpen) {
			return nil, domain.NewAppError(domain.ErrCodeExternalProvider, "AI service circuit breaker is OPEN", cbErr)
		}

		// Exponential backoff with jitter
		backoff := time.Duration(1<<attempt)*100*time.Millisecond + time.Duration(rand.Intn(50))*time.Millisecond
		time.Sleep(backoff)
	}

	return nil, domain.WrapError(domain.ErrCodeExternalProvider, "Cloudflare Workers AI request failed after retries", lastErr)
}

func (c *Client) doPost(ctx context.Context, url string, reqPayload *ChatRequest) (*ChatResponse, error) {
	reqBody, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to marshal AI request", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to create AI HTTP request", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+c.apiToken)
	httpReq.Header.Set("Content-Type", "application/json")

	httpResp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	bodyBytes, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to read AI response body", err)
	}

	if httpResp.StatusCode >= 400 {
		return nil, fmt.Errorf("Cloudflare AI API returned HTTP %d: %s", httpResp.StatusCode, string(bodyBytes))
	}

	var envelope cfRunEnvelope
	if err := json.Unmarshal(bodyBytes, &envelope); err != nil {
		return nil, domain.WrapError(domain.ErrCodeExternalProvider, "failed to decode AI response envelope", err)
	}

	if !envelope.Success && len(envelope.Errors) > 0 {
		return nil, fmt.Errorf("Cloudflare AI error: %s (code %d)", envelope.Errors[0].Message, envelope.Errors[0].Code)
	}

	// Parse result payload
	chatResp := &ChatResponse{
		RawJSON: envelope.Result,
	}

	// Cloudflare can return:
	// 1. { "response": "..." }
	// 2. { "response": "...", "tool_calls": [...] }
	// 3. raw text or JSON object
	var resultMap map[string]interface{}
	if err := json.Unmarshal(envelope.Result, &resultMap); err == nil {
		if text, ok := resultMap["response"].(string); ok {
			chatResp.Response = strings.TrimSpace(text)
		}

		if rawCalls, ok := resultMap["tool_calls"].([]interface{}); ok {
			for _, item := range rawCalls {
				callBytes, _ := json.Marshal(item)
				var call RawToolCall
				if err := json.Unmarshal(callBytes, &call); err == nil {
					// Normalize tool call structure
					if call.Function != nil && call.Name == "" {
						call.Name = call.Function.Name
					}
					chatResp.ToolCalls = append(chatResp.ToolCalls, call)
				}
			}
		}
	} else {
		// Fallback: direct string
		var rawString string
		if err := json.Unmarshal(envelope.Result, &rawString); err == nil {
			chatResp.Response = strings.TrimSpace(rawString)
		}
	}

	return chatResp, nil
}
