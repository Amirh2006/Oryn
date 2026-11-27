package domain

import (
	"context"
	"encoding/json"
	"time"
)

// MessageSender represents who authored the message
type MessageSender string

const (
	SenderUser      MessageSender = "user"
	SenderAssistant MessageSender = "assistant"
	SenderSystem    MessageSender = "system"
)

// Conversation represents a multi-turn chat session with the AI Agent
type Conversation struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ToolCallRecord captures tool invocations executed by the agent
type ToolCallRecord struct {
	ToolName  string          `json:"toolName"`
	Arguments json.RawMessage `json:"arguments"`
	Result    json.RawMessage `json:"result,omitempty"`
}

// Message represents an individual message in a conversation
type Message struct {
	ID             string           `json:"id"`
	ConversationID string           `json:"conversationId"`
	Sender         MessageSender    `json:"sender"`
	Content        string           `json:"content"`
	ToolCalls      []ToolCallRecord `json:"toolCalls,omitempty"`
	CreatedAt      time.Time        `json:"createdAt"`
}

// ConversationSummary captures compressed past conversation context
type ConversationSummary struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId"`
	Summary        string    `json:"summary"`
	LastMessageID  string    `json:"lastMessageId"`
	CreatedAt      time.Time `json:"createdAt"`
}

// UserMemory represents transparent long-term taste preferences extracted by the agent
type UserMemory struct {
	ID                   string    `json:"id"`
	UserID               string    `json:"userId"`
	Category             string    `json:"category"`
	Key                  string    `json:"key"`
	Value                string    `json:"value"`
	Confidence           float64   `json:"confidence"`
	SourceConversationID *string   `json:"sourceConversationId,omitempty"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// AIUsage represents daily neuron consumption metrics for quota protection
type AIUsage struct {
	ID           string    `json:"id"`
	UserID       string    `json:"userId"`
	UsageDate    time.Time `json:"usageDate"`
	ModelName    string    `json:"modelName"`
	NeuronsUsed  int       `json:"neuronsUsed"`
	RequestCount int       `json:"requestCount"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// ConversationRepository defines persistence operations for AI conversations
type ConversationRepository interface {
	CreateConversation(ctx context.Context, conv *Conversation) error
	GetConversationByID(ctx context.Context, id, userID string) (*Conversation, error)
	GetUserConversations(ctx context.Context, userID string, limit, offset int) ([]Conversation, error)
	UpdateConversationTitle(ctx context.Context, id, userID, title string) error
	DeleteConversation(ctx context.Context, id, userID string) error

	AddMessage(ctx context.Context, msg *Message) error
	GetMessages(ctx context.Context, conversationID string, limit int) ([]Message, error)

	SaveSummary(ctx context.Context, summary *ConversationSummary) error
	GetSummary(ctx context.Context, conversationID string) (*ConversationSummary, error)
}

// MemoryRepository defines operations for transparent long-term memory
type MemoryRepository interface {
	UpsertMemory(ctx context.Context, mem *UserMemory) error
	GetUserMemory(ctx context.Context, userID string) ([]UserMemory, error)
	DeleteMemory(ctx context.Context, memoryID, userID string) error
}

// AIUsageRepository defines operations for tracking daily Neuron consumption
type AIUsageRepository interface {
	RecordUsage(ctx context.Context, userID, modelName string, neurons int) error
	GetUserDailyUsage(ctx context.Context, userID string, date time.Time) (int, error)
	GetGlobalDailyUsage(ctx context.Context, date time.Time) (int, error)
}
