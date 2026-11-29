package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Amirh2006/Oryn/backend/internal/adapter/cloudflare"
	"github.com/Amirh2006/Oryn/backend/internal/config"
	"github.com/Amirh2006/Oryn/backend/internal/domain"
	"github.com/Amirh2006/Oryn/backend/internal/platform/ai/agent"
	"github.com/google/uuid"
)

type AIUsecase struct {
	agent        *agent.Agent
	cfClient     *cloudflare.Client
	convRepo     domain.ConversationRepository
	memoryRepo   domain.MemoryRepository
	usageRepo    domain.AIUsageRepository
	dailyBudget  int
	userDailyCap int
}

func NewAIUsecase(
	ag *agent.Agent,
	cfClient *cloudflare.Client,
	convRepo domain.ConversationRepository,
	memoryRepo domain.MemoryRepository,
	usageRepo domain.AIUsageRepository,
	cfg config.CloudflareConfig,
) *AIUsecase {
	budget := cfg.DailyNeuronBudget
	if budget <= 0 {
		budget = 10000
	}
	userCap := budget / 5 // Default per-user cap: 20% of daily global budget
	if userCap < 500 {
		userCap = 500
	}

	return &AIUsecase{
		agent:        ag,
		cfClient:     cfClient,
		convRepo:     convRepo,
		memoryRepo:   memoryRepo,
		usageRepo:    usageRepo,
		dailyBudget:  budget,
		userDailyCap: userCap,
	}
}

type ChatStreamRequest struct {
	UserID         string
	ConversationID string
	Message        string
	StreamCallback agent.EventCallback
}

// ChatStream coordinates quota check, agent reasoning, persistence, and SSE callbacks
func (u *AIUsecase) ChatStream(ctx context.Context, req *ChatStreamRequest) error {
	today := time.Now().UTC()

	// 1. Quota Enforcement (Global 10,000 Neurons/day and User Cap)
	globalUsed, err := u.usageRepo.GetGlobalDailyUsage(ctx, today)
	if err == nil && globalUsed >= u.dailyBudget {
		return domain.NewAppError(domain.ErrCodeRateLimited, "Global daily AI Neuron quota exceeded. Discovery & search tools remain fully operational.", nil)
	}

	if req.UserID != "" {
		userUsed, err := u.usageRepo.GetUserDailyUsage(ctx, req.UserID, today)
		if err == nil && userUsed >= u.userDailyCap {
			return domain.NewAppError(domain.ErrCodeRateLimited, "You have reached your personal daily AI quota. Please try again tomorrow.", nil)
		}
	}

	// 2. Ensure Conversation Exists
	var conv *domain.Conversation
	if req.ConversationID != "" {
		conv, err = u.convRepo.GetConversationByID(ctx, req.ConversationID, req.UserID)
		if err != nil && !domain.IsAppError(err, domain.ErrCodeNotFound) {
			return err
		}
	}

	if conv == nil {
		title := req.Message
		if len(title) > 40 {
			title = title[:40] + "..."
		}
		conv = &domain.Conversation{
			ID:     uuid.New().String(),
			UserID: req.UserID,
			Title:  title,
		}
		if err := u.convRepo.CreateConversation(ctx, conv); err != nil {
			return err
		}
		req.ConversationID = conv.ID
	}

	// 3. Load Context (History, Summary, Transparent Memory)
	history, _ := u.convRepo.GetMessages(ctx, req.ConversationID, 12)

	var activeSummary string
	if summaryObj, err := u.convRepo.GetSummary(ctx, req.ConversationID); err == nil && summaryObj != nil {
		activeSummary = summaryObj.Summary
	}

	var userMemories []domain.UserMemory
	if req.UserID != "" {
		userMemories, _ = u.memoryRepo.GetUserMemory(ctx, req.UserID)
	}

	// 4. Save User Input Message
	userMsg := &domain.Message{
		ID:             uuid.New().String(),
		ConversationID: req.ConversationID,
		Sender:         domain.SenderUser,
		Content:        req.Message,
	}
	_ = u.convRepo.AddMessage(ctx, userMsg)

	// 5. Execute Agent ReAct Loop with Context Cancellation
	agentReq := &agent.AgentRequest{
		UserID:        req.UserID,
		UserPrompt:    req.Message,
		History:       history,
		UserMemory:    userMemories,
		ActiveSummary: activeSummary,
		Callback:      req.StreamCallback,
	}

	agentResult, err := u.agent.Run(ctx, agentReq)
	if err != nil {
		return err
	}

	// 6. Save Assistant Message with Tool Records
	assistantMsg := &domain.Message{
		ID:             uuid.New().String(),
		ConversationID: req.ConversationID,
		Sender:         domain.SenderAssistant,
		Content:        agentResult.FinalResponse,
		ToolCalls:      agentResult.ExecutedTools,
	}
	_ = u.convRepo.AddMessage(ctx, assistantMsg)

	// 7. Track Neuron Usage
	if req.UserID != "" {
		_ = u.usageRepo.RecordUsage(ctx, req.UserID, "main", agentResult.NeuronsUsed)
	}

	// 8. Background Summarization & Taste Profiling if conversation is maturing
	if len(history) >= 6 && req.UserID != "" {
		go u.backgroundMemoryExtraction(conv.ID, req.UserID)
	}

	return nil
}

// backgroundMemoryExtraction uses the Lightweight model to extract user preferences
func (u *AIUsecase) backgroundMemoryExtraction(conversationID, userID string) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	messages, err := u.convRepo.GetMessages(bgCtx, conversationID, 10)
	if err != nil || len(messages) < 4 {
		return
	}

	var convTranscript strings.Builder
	for _, m := range messages {
		convTranscript.WriteString(fmt.Sprintf("%s: %s\n", m.Sender, m.Content))
	}

	prompt := fmt.Sprintf(`Analyze the following conversation between a movie enthusiast and an AI assistant.
Extract 1 to 3 long-term taste preferences or dislikes as JSON array:
[{"category": "genres|directors|actors|tropes|general", "key": "short_snake_case_key", "value": "concise description", "confidence": 0.85}]
Only return pure JSON without markdown code blocks.

Transcript:
%s`, convTranscript.String())

	resp, err := u.cfClient.Generate(bgCtx, cloudflare.ModelRoleLightweight, &cloudflare.ChatRequest{
		Messages: []cloudflare.ChatMessage{
			{Role: "user", Content: prompt},
		},
		Temperature: 0.1,
	})
	if err != nil {
		slog.Debug("Background preference extraction skipped", slog.String("error", err.Error()))
		return
	}

	cleanJSON := strings.TrimSpace(resp.Response)
	cleanJSON = strings.TrimPrefix(cleanJSON, "```json")
	cleanJSON = strings.TrimPrefix(cleanJSON, "```")
	cleanJSON = strings.TrimSuffix(cleanJSON, "```")
	cleanJSON = strings.TrimSpace(cleanJSON)

	var extracted []struct {
		Category   string  `json:"category"`
		Key        string  `json:"key"`
		Value      string  `json:"value"`
		Confidence float64 `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(cleanJSON), &extracted); err == nil {
		for _, item := range extracted {
			if item.Key != "" && item.Value != "" {
				_ = u.memoryRepo.UpsertMemory(bgCtx, &domain.UserMemory{
					UserID:               userID,
					Category:             item.Category,
					Key:                  item.Key,
					Value:                item.Value,
					Confidence:           item.Confidence,
					SourceConversationID: &conversationID,
				})
			}
		}
	}
}

// Conversation Management Methods

func (u *AIUsecase) GetUserConversations(ctx context.Context, userID string, limit, offset int) ([]domain.Conversation, error) {
	return u.convRepo.GetUserConversations(ctx, userID, limit, offset)
}

func (u *AIUsecase) GetConversationDetails(ctx context.Context, convID, userID string) (*domain.Conversation, []domain.Message, error) {
	conv, err := u.convRepo.GetConversationByID(ctx, convID, userID)
	if err != nil {
		return nil, nil, err
	}
	messages, err := u.convRepo.GetMessages(ctx, convID, 50)
	if err != nil {
		return nil, nil, err
	}
	return conv, messages, nil
}

func (u *AIUsecase) DeleteConversation(ctx context.Context, convID, userID string) error {
	return u.convRepo.DeleteConversation(ctx, convID, userID)
}

// Transparent User Memory Management Methods

func (u *AIUsecase) GetUserMemory(ctx context.Context, userID string) ([]domain.UserMemory, error) {
	return u.memoryRepo.GetUserMemory(ctx, userID)
}

func (u *AIUsecase) DeleteMemory(ctx context.Context, memoryID, userID string) error {
	return u.memoryRepo.DeleteMemory(ctx, memoryID, userID)
}

func (u *AIUsecase) GetUserDailyUsage(ctx context.Context, userID string) (int, int, error) {
	today := time.Now().UTC()
	userUsed, err := u.usageRepo.GetUserDailyUsage(ctx, userID, today)
	if err != nil {
		return 0, u.userDailyCap, err
	}
	return userUsed, u.userDailyCap, nil
}
