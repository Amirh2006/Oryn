package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Amirh2006/Oryn/backend/internal/adapter/cloudflare"
	"github.com/Amirh2006/Oryn/backend/internal/config"
	"github.com/Amirh2006/Oryn/backend/internal/domain"
	"github.com/Amirh2006/Oryn/backend/internal/platform/ai/agent"
	"github.com/Amirh2006/Oryn/backend/internal/platform/ai/tools"
	"github.com/Amirh2006/Oryn/backend/internal/platform/resilience"
	"github.com/Amirh2006/Oryn/backend/internal/platform/security"
	"github.com/Amirh2006/Oryn/backend/internal/transport/http/middleware"
	"github.com/Amirh2006/Oryn/backend/internal/usecase"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

type mockAIConvRepo struct {
	mu       sync.Mutex
	convs    map[string]*domain.Conversation
	messages map[string][]domain.Message
}

func (m *mockAIConvRepo) CreateConversation(ctx context.Context, conv *domain.Conversation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.convs[conv.ID] = conv
	return nil
}
func (m *mockAIConvRepo) GetConversationByID(ctx context.Context, id, userID string) (*domain.Conversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.convs[id]; ok {
		return c, nil
	}
	return nil, domain.ErrNotFound
}
func (m *mockAIConvRepo) GetUserConversations(ctx context.Context, userID string, limit, offset int) ([]domain.Conversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res []domain.Conversation
	for _, c := range m.convs {
		if c.UserID == userID {
			res = append(res, *c)
		}
	}
	return res, nil
}
func (m *mockAIConvRepo) UpdateConversationTitle(ctx context.Context, id, userID, title string) error {
	return nil
}
func (m *mockAIConvRepo) DeleteConversation(ctx context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.convs, id)
	return nil
}
func (m *mockAIConvRepo) AddMessage(ctx context.Context, msg *domain.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages[msg.ConversationID] = append(m.messages[msg.ConversationID], *msg)
	return nil
}
func (m *mockAIConvRepo) GetMessages(ctx context.Context, conversationID string, limit int) ([]domain.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.messages[conversationID], nil
}
func (m *mockAIConvRepo) SaveSummary(ctx context.Context, summary *domain.ConversationSummary) error {
	return nil
}
func (m *mockAIConvRepo) GetSummary(ctx context.Context, conversationID string) (*domain.ConversationSummary, error) {
	return nil, nil
}

type mockAIMemoryRepo struct {
	mu       sync.Mutex
	memories map[string][]domain.UserMemory
}

func (m *mockAIMemoryRepo) UpsertMemory(ctx context.Context, mem *domain.UserMemory) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memories[mem.UserID] = append(m.memories[mem.UserID], *mem)
	return nil
}
func (m *mockAIMemoryRepo) GetUserMemory(ctx context.Context, userID string) ([]domain.UserMemory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.memories[userID], nil
}
func (m *mockAIMemoryRepo) DeleteMemory(ctx context.Context, memoryID, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.memories, userID)
	return nil
}

type mockAIUsageRepo struct {
	usage int
}

func (m *mockAIUsageRepo) RecordUsage(ctx context.Context, userID, modelName string, neurons int) error {
	m.usage += neurons
	return nil
}
func (m *mockAIUsageRepo) GetUserDailyUsage(ctx context.Context, userID string, date time.Time) (int, error) {
	return m.usage, nil
}
func (m *mockAIUsageRepo) GetGlobalDailyUsage(ctx context.Context, date time.Time) (int, error) {
	return m.usage, nil
}

func setupAITestRouter() (*gin.Engine, *AIHandler, string) {
	gin.SetMode(gin.TestMode)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := struct {
			Success bool            `json:"success"`
			Result  json.RawMessage `json:"result"`
		}{
			Success: true,
			Result:  json.RawMessage(`{"response":"Here is an AI response."}`),
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))

	cb := resilience.NewCircuitBreaker(resilience.CircuitBreakerConfig{
		MaxFailures:       3,
		ResetTimeout:      time.Second,
		HalfOpenSuccesses: 1,
	})
	router := cloudflare.NewModelRouter(config.CloudflareConfig{MainModel: "test-model"})
	cfClient := cloudflare.NewClient(config.CloudflareConfig{
		AccountID: "test-acc",
		APIToken:  "test-tok",
	}, cb, router)
	cfClient.SetBaseURL(server.URL)

	reg := tools.NewRegistry()
	ag := agent.NewAgent(cfClient, reg)

	convRepo := &mockAIConvRepo{
		convs:    make(map[string]*domain.Conversation),
		messages: make(map[string][]domain.Message),
	}
	memRepo := &mockAIMemoryRepo{
		memories: make(map[string][]domain.UserMemory),
	}
	usageRepo := &mockAIUsageRepo{}

	uc := usecase.NewAIUsecase(ag, cfClient, convRepo, memRepo, usageRepo, config.CloudflareConfig{DailyNeuronBudget: 10000})
	handler := NewAIHandler(uc)

	jwtSecret := "super-secure-jwt-test-secret-key-32b"
	jwtMgr := security.NewJWTManager(jwtSecret, time.Hour, 24*time.Hour)
	tokenPair, _ := jwtMgr.GenerateTokenPair("user-ai-1", "ai@oryn.app")
	validToken := tokenPair.AccessToken

	r := gin.New()
	authMiddleware := middleware.Auth(jwtMgr)
	optAuthMiddleware := middleware.OptionalAuth(jwtMgr)

	ai := r.Group("/api/v1/ai")
	{
		ai.POST("/chat", optAuthMiddleware, handler.ChatStream)
		ai.GET("/conversations", authMiddleware, handler.GetConversations)
		ai.GET("/conversations/:id", authMiddleware, handler.GetConversationDetails)
		ai.DELETE("/conversations/:id", authMiddleware, handler.DeleteConversation)
		ai.GET("/memory", authMiddleware, handler.GetMemory)
		ai.DELETE("/memory/:id", authMiddleware, handler.DeleteMemory)
		ai.GET("/usage", authMiddleware, handler.GetUsage)
	}

	return r, handler, validToken
}

func TestAIHandler_ChatStream(t *testing.T) {
	router, _, token := setupAITestRouter()

	chatPayload := map[string]string{
		"message": "Hello Oryn AI",
	}
	body, _ := json.Marshal(chatPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/chat", bytes.NewBuffer(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
	responseBody := rec.Body.String()
	assert.Contains(t, responseBody, "event: chunk")
	assert.Contains(t, responseBody, "Here is an AI response.")
	assert.Contains(t, responseBody, "event: done")
}

func TestAIHandler_UsageAndMemory(t *testing.T) {
	router, _, token := setupAITestRouter()

	// 1. Get Usage
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ai/usage", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)

	// 2. Get Memory
	req = httptest.NewRequest(http.MethodGet, "/api/v1/ai/memory", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}
