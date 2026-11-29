package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/Amirh2006/Oryn/backend/internal/adapter/cloudflare"
	"github.com/Amirh2006/Oryn/backend/internal/domain"
	"github.com/Amirh2006/Oryn/backend/internal/platform/ai/tools"
)

const (
	MaxAgentIterations = 3
	BaseTurnNeurons    = 25
	ToolCallNeurons    = 15
)

type EventType string

const (
	EventToolCall   EventType = "tool_call"
	EventToolResult EventType = "tool_result"
	EventChunk      EventType = "chunk"
	EventDone       EventType = "done"
	EventError      EventType = "error"
)

type AgentEvent struct {
	Type      EventType   `json:"type"`
	ToolName  string      `json:"toolName,omitempty"`
	Payload   interface{} `json:"payload,omitempty"`
	Content   string      `json:"content,omitempty"`
	Neurons   int         `json:"neurons,omitempty"`
}

type EventCallback func(event AgentEvent)

type Agent struct {
	cfClient *cloudflare.Client
	tools    *tools.Registry
}

func NewAgent(cfClient *cloudflare.Client, registry *tools.Registry) *Agent {
	return &Agent{
		cfClient: cfClient,
		tools:    registry,
	}
}

// SystemPrompt provides foundational guidance in English for maximum reasoning and tool accuracy
const SystemPrompt = `You are Oryn AI, an intelligent, empathetic, and expert movie and TV series recommendation assistant.

STRICT OPERATIONAL DIRECTIVES:
1. Tool Execution: All tool names, parameters, and structured queries must be in English.
2. Anti-Hallucination Rule: You must NEVER invent or guess ratings, release years, cast, crew, or synopses. All factual media details MUST come from verified tool execution. If you do not have data, invoke the appropriate search or discovery tool.
3. Language Matching: You MUST respond in the EXACT language used by the user. If the user addresses you in Persian (Farsi), your final response must be in fluent Persian while keeping titles recognizable. If the user addresses you in English, respond in English.
4. Recommendation Style: Present rich, helpful recommendations highlighting the movie or series title, release year, rating, genre, and why it matches the user's taste or mood.
5. Limit Iterations: Be concise, direct, and synthesize answers promptly.`

type AgentRequest struct {
	UserID        string
	UserPrompt    string
	History       []domain.Message
	UserMemory    []domain.UserMemory
	ActiveSummary string
	Callback      EventCallback
}

type AgentResult struct {
	FinalResponse string
	ExecutedTools []domain.ToolCallRecord
	NeuronsUsed   int
}

// Run executes the ReAct loop capped at MaxAgentIterations
func (a *Agent) Run(ctx context.Context, req *AgentRequest) (*AgentResult, error) {
	neuronsUsed := BaseTurnNeurons
	toolDefs := a.tools.ToDefinitions()

	// 1. Build messages payload
	var messages []cloudflare.ChatMessage

	// Injected System Prompt
	systemContent := SystemPrompt
	if req.ActiveSummary != "" {
		systemContent += fmt.Sprintf("\n\nPREVIOUS CONVERSATION CONTEXT:\n%s", req.ActiveSummary)
	}
	if len(req.UserMemory) > 0 {
		var memLines []string
		for _, m := range req.UserMemory {
			memLines = append(memLines, fmt.Sprintf("- %s: %s", m.Key, m.Value))
		}
		systemContent += fmt.Sprintf("\n\nUSER TASTE PROFILE & MEMORY:\n%s", strings.Join(memLines, "\n"))
	}

	messages = append(messages, cloudflare.ChatMessage{
		Role:    "system",
		Content: systemContent,
	})

	// Append prior history
	for _, m := range req.History {
		messages = append(messages, cloudflare.ChatMessage{
			Role:    string(m.Sender),
			Content: m.Content,
		})
	}

	// Current user turn
	messages = append(messages, cloudflare.ChatMessage{
		Role:    "user",
		Content: req.UserPrompt,
	})

	var executedTools []domain.ToolCallRecord
	var finalResponse string

	// 2. ReAct Loop capped at MaxAgentIterations
	for iteration := 1; iteration <= MaxAgentIterations; iteration++ {
		select {
		case <-ctx.Done():
			if req.Callback != nil {
				req.Callback(AgentEvent{Type: EventError, Content: "Request canceled by client"})
			}
			return nil, ctx.Err()
		default:
		}

		slog.Debug("Executing agent ReAct iteration", slog.Int("iteration", iteration), slog.Int("messages_count", len(messages)))

		// Decide if tools should be passed (in last iteration, encourage direct synthesis)
		var currentTools []cloudflare.ToolDefinition
		if iteration < MaxAgentIterations {
			currentTools = toolDefs
		}

		resp, err := a.cfClient.Generate(ctx, cloudflare.ModelRoleMain, &cloudflare.ChatRequest{
			Messages:    messages,
			Tools:       currentTools,
			Temperature: 0.3,
		})
		if err != nil {
			if req.Callback != nil {
				req.Callback(AgentEvent{Type: EventError, Content: err.Error()})
			}
			return nil, err
		}

		neuronsUsed += 15

		// If model produced tool calls and not on final iteration
		if len(resp.ToolCalls) > 0 && iteration < MaxAgentIterations {
			// Append assistant response to message chain
			messages = append(messages, cloudflare.ChatMessage{
				Role:      "assistant",
				Content:   resp.Response,
				ToolCalls: resp.ToolCalls,
			})

			for _, tc := range resp.ToolCalls {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				default:
				}

				toolName := tc.Name
				if toolName == "" && tc.Function != nil {
					toolName = tc.Function.Name
				}

				var rawArgs json.RawMessage
				if tc.Function != nil && tc.Function.Arguments != "" {
					rawArgs = json.RawMessage(tc.Function.Arguments)
				} else if tc.ArgsRaw != nil {
					rawArgs = *tc.ArgsRaw
				}

				// Emit tool call event
				if req.Callback != nil {
					req.Callback(AgentEvent{
						Type:     EventToolCall,
						ToolName: toolName,
						Payload:  string(rawArgs),
					})
				}

				toolObj, ok := a.tools.Get(toolName)
				var toolResultStr string
				if !ok {
					toolResultStr = fmt.Sprintf(`{"error":"tool %s not found"}`, toolName)
				} else {
					res, execErr := toolObj.Execute(ctx, req.UserID, rawArgs)
					if execErr != nil {
						toolResultStr = fmt.Sprintf(`{"error":%q}`, execErr.Error())
					} else {
						resBytes, _ := json.Marshal(res)
						toolResultStr = string(resBytes)
					}
				}

				neuronsUsed += ToolCallNeurons
				executedTools = append(executedTools, domain.ToolCallRecord{
					ToolName:  toolName,
					Arguments: rawArgs,
					Result:    json.RawMessage(toolResultStr),
				})

				// Emit tool result event
				if req.Callback != nil {
					req.Callback(AgentEvent{
						Type:     EventToolResult,
						ToolName: toolName,
						Payload:  toolResultStr,
					})
				}

				// Append tool execution result back to conversation
				messages = append(messages, cloudflare.ChatMessage{
					Role:       "tool",
					Name:       toolName,
					Content:    toolResultStr,
					ToolCallID: tc.ID,
				})
			}
			// Continue loop to let model reason on tool results
			continue
		}

		// Otherwise, model returned final synthesized text
		finalResponse = resp.Response
		if finalResponse == "" && len(resp.ToolCalls) == 0 {
			finalResponse = "I have reviewed your request, but could not produce a response at this time."
		}

		if req.Callback != nil {
			req.Callback(AgentEvent{
				Type:    EventChunk,
				Content: finalResponse,
			})
		}
		break
	}

	if req.Callback != nil {
		req.Callback(AgentEvent{
			Type:    EventDone,
			Neurons: neuronsUsed,
		})
	}

	return &AgentResult{
		FinalResponse: finalResponse,
		ExecutedTools: executedTools,
		NeuronsUsed:   neuronsUsed,
	}, nil
}
