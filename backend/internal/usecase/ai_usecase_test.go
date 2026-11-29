package usecase

import (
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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockConvRepo struct {
	mu       sync.Mutex
	convs    map[string]*domain.Conversation
	messages map[string][]domain.Message
}

func newMockConvRepo() *mockConvRepo {
	return &mockConvRepo{
		convs:    make(map[string]*domain.Conversation),
		messages: make(map[string][]domain.Message),
	}
}

func (m *mockConvRepo) CreateConversation(ctx context.Context, conv *domain.Conversation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.convs[conv.ID] = conv
	return nil
}
func (m *mockConvRepo) GetConversationByID(ctx context.Context, id, userID string) (*domain.Conversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.convs[id]
	if !ok || (c.UserID != userID && c.UserID != "") {
		return nil, domain.ErrNotFound
	}
	return c, nil
}
func (m *mockConvRepo) GetUserConversations(ctx context.Context, userID string, limit, offset int) ([]domain.Conversation, error) {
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
func (m *mockConvRepo) UpdateConversationTitle(ctx context.Context, id, userID, title string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.convs[id]; ok {
		c.Title = title
		return nil
	}
	return domain.ErrNotFound
}
func (m *mockConvRepo) DeleteConversation(ctx context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.convs, id)
	return nil
}
func (m *mockConvRepo) AddMessage(ctx context.Context, msg *domain.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages[msg.ConversationID] = append(m.messages[msg.ConversationID], *msg)
	return nil
}
func (m *mockConvRepo) GetMessages(ctx context.Context, conversationID string, limit int) ([]domain.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.messages[conversationID], nil
}
func (m *mockConvRepo) SaveSummary(ctx context.Context, summary *domain.ConversationSummary) error {
	return nil
}
func (m *mockConvRepo) GetSummary(ctx context.Context, conversationID string) (*domain.ConversationSummary, error) {
	return nil, nil
}

type mockMemoryRepo struct {
	mu       sync.Mutex
	memories map[string][]domain.UserMemory
}

func newMockMemoryRepo() *mockMemoryRepo {
	return &mockMemoryRepo{memories: make(map[string][]domain.UserMemory)}
}
func (m *mockMemoryRepo) UpsertMemory(ctx context.Context, mem *domain.UserMemory) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memories[mem.UserID] = append(m.memories[mem.UserID], *mem)
	return nil
}
func (m *mockMemoryRepo) GetUserMemory(ctx context.Context, userID string) ([]domain.UserMemory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.memories[userID], nil
}
func (m *mockMemoryRepo) DeleteMemory(ctx context.Context, memoryID, userID string) error {
	return nil
}

type mockUsageRepo struct {
	mu     sync.Mutex
	usage  map[string]int
	global int
}

func newMockUsageRepo() *mockUsageRepo {
	return &mockUsageRepo{usage: make(map[string]int)}
}
func (m *mockUsageRepo) RecordUsage(ctx context.Context, userID, modelName string, neurons int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage[userID] += neurons
	m.global += neurons
	return nil
}
func (m *mockUsageRepo) GetUserDailyUsage(ctx context.Context, userID string, date time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usage[userID], nil
}
func (m *mockUsageRepo) GetGlobalDailyUsage(ctx context.Context, date time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.global, nil
}

func TestAIUsecase_ChatStream_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := struct {
			Success bool            `json:"success"`
			Result  json.RawMessage `json:"result"`
		}{
			Success: true,
			Result:  json.RawMessage(`{"response":"I recommend watching Arrival (2016)."}`),
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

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

	convRepo := newMockConvRepo()
	memRepo := newMockMemoryRepo()
	usageRepo := newMockUsageRepo()

	uc := NewAIUsecase(ag, cfClient, convRepo, memRepo, usageRepo, config.CloudflareConfig{DailyNeuronBudget: 10000})

	var receivedChunks []string
	err := uc.ChatStream(context.Background(), &ChatStreamRequest{
		UserID:  "user-100",
		Message: "Recommend a sci-fi movie",
		StreamCallback: func(event agent.AgentEvent) {
			if event.Type == agent.EventChunk {
				receivedChunks = append(receivedChunks, event.Content)
			}
		},
	})

	require.NoError(t, err)
	assert.NotEmpty(t, receivedChunks)
	assert.Contains(t, receivedChunks[0], "Arrival")

	// Check conversation was persisted
	convs, err := uc.GetUserConversations(context.Background(), "user-100", 10, 0)
	require.NoError(t, err)
	assert.Len(t, convs, 1)

	// Check usage was recorded
	used, cap, err := uc.GetUserDailyUsage(context.Background(), "user-100")
	require.NoError(t, err)
	assert.True(t, used > 0)
	assert.Equal(t, 2000, cap)
}

func TestAIUsecase_ChatStream_QuotaExceeded(t *testing.T) {
	usageRepo := newMockUsageRepo()
	usageRepo.global = 10500 // Exceed 10,000 budget

	uc := NewAIUsecase(nil, nil, nil, nil, usageRepo, config.CloudflareConfig{DailyNeuronBudget: 10000})

	err := uc.ChatStream(context.Background(), &ChatStreamRequest{
		UserID:  "user-200",
		Message: "Hello",
	})

	require.Error(t, err)
	assert.True(t, domain.IsAppError(err, domain.ErrCodeRateLimited))
}
