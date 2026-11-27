package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Amirh2006/Oryn/backend/internal/domain"
	"github.com/google/uuid"
)

// ConversationRepo implements domain.ConversationRepository
type ConversationRepo struct {
	db *DB
}

func NewConversationRepo(db *DB) *ConversationRepo {
	return &ConversationRepo{db: db}
}

func (r *ConversationRepo) CreateConversation(ctx context.Context, conv *domain.Conversation) error {
	if conv.ID == "" {
		conv.ID = uuid.New().String()
	}
	now := time.Now().UTC()
	conv.CreatedAt = now
	conv.UpdatedAt = now

	query := `
		INSERT INTO conversations (id, user_id, title, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5)
	`
	_, err := r.db.ExecContext(ctx, query, conv.ID, conv.UserID, conv.Title, conv.CreatedAt, conv.UpdatedAt)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to create conversation", err)
	}
	return nil
}

func (r *ConversationRepo) GetConversationByID(ctx context.Context, id, userID string) (*domain.Conversation, error) {
	query := `
		SELECT id, user_id, title, created_at, updated_at
		FROM conversations
		WHERE id = $1 AND user_id = $2
	`
	conv := &domain.Conversation{}
	err := r.db.QueryRowContext(ctx, query, id, userID).Scan(
		&conv.ID,
		&conv.UserID,
		&conv.Title,
		&conv.CreatedAt,
		&conv.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to get conversation", err)
	}
	return conv, nil
}

func (r *ConversationRepo) GetUserConversations(ctx context.Context, userID string, limit, offset int) ([]domain.Conversation, error) {
	if limit <= 0 {
		limit = 20
	}
	query := `
		SELECT id, user_id, title, created_at, updated_at
		FROM conversations
		WHERE user_id = $1
		ORDER BY updated_at DESC
		LIMIT $2 OFFSET $3
	`
	rows, err := r.db.QueryContext(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to query user conversations", err)
	}
	defer rows.Close()

	var convs []domain.Conversation
	for rows.Next() {
		var c domain.Conversation
		if err := rows.Scan(&c.ID, &c.UserID, &c.Title, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, domain.WrapError(domain.ErrCodeInternal, "failed to scan conversation", err)
		}
		convs = append(convs, c)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "error iterating conversations", err)
	}
	return convs, nil
}

func (r *ConversationRepo) UpdateConversationTitle(ctx context.Context, id, userID, title string) error {
	query := `
		UPDATE conversations
		SET title = $1, updated_at = $2
		WHERE id = $3 AND user_id = $4
	`
	res, err := r.db.ExecContext(ctx, query, title, time.Now().UTC(), id, userID)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to update conversation title", err)
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ConversationRepo) DeleteConversation(ctx context.Context, id, userID string) error {
	query := `DELETE FROM conversations WHERE id = $1 AND user_id = $2`
	res, err := r.db.ExecContext(ctx, query, id, userID)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to delete conversation", err)
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ConversationRepo) AddMessage(ctx context.Context, msg *domain.Message) error {
	if msg.ID == "" {
		msg.ID = uuid.New().String()
	}
	msg.CreatedAt = time.Now().UTC()

	var toolCallsJSON []byte
	var err error
	if len(msg.ToolCalls) > 0 {
		toolCallsJSON, err = json.Marshal(msg.ToolCalls)
		if err != nil {
			return domain.WrapError(domain.ErrCodeInternal, "failed to marshal tool calls", err)
		}
	}

	query := `
		INSERT INTO messages (id, conversation_id, sender, content, tool_calls, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	_, err = r.db.ExecContext(ctx, query, msg.ID, msg.ConversationID, msg.Sender, msg.Content, toolCallsJSON, msg.CreatedAt)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to insert message", err)
	}

	// Update conversation updated_at
	_, _ = r.db.ExecContext(ctx, `UPDATE conversations SET updated_at = $1 WHERE id = $2`, msg.CreatedAt, msg.ConversationID)

	return nil
}

func (r *ConversationRepo) GetMessages(ctx context.Context, conversationID string, limit int) ([]domain.Message, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `
		SELECT id, conversation_id, sender, content, tool_calls, created_at
		FROM messages
		WHERE conversation_id = $1
		ORDER BY created_at ASC
		LIMIT $2
	`
	rows, err := r.db.QueryContext(ctx, query, conversationID, limit)
	if err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to query messages", err)
	}
	defer rows.Close()

	var messages []domain.Message
	for rows.Next() {
		var m domain.Message
		var toolCallsJSON []byte
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.Sender, &m.Content, &toolCallsJSON, &m.CreatedAt); err != nil {
			return nil, domain.WrapError(domain.ErrCodeInternal, "failed to scan message", err)
		}
		if len(toolCallsJSON) > 0 {
			_ = json.Unmarshal(toolCallsJSON, &m.ToolCalls)
		}
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "error iterating messages", err)
	}
	return messages, nil
}

func (r *ConversationRepo) SaveSummary(ctx context.Context, summary *domain.ConversationSummary) error {
	if summary.ID == "" {
		summary.ID = uuid.New().String()
	}
	summary.CreatedAt = time.Now().UTC()

	query := `
		INSERT INTO conversation_summaries (id, conversation_id, summary, last_message_id, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (conversation_id)
		DO UPDATE SET summary = EXCLUDED.summary, last_message_id = EXCLUDED.last_message_id, created_at = EXCLUDED.created_at
	`
	_, err := r.db.ExecContext(ctx, query, summary.ID, summary.ConversationID, summary.Summary, summary.LastMessageID, summary.CreatedAt)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to save conversation summary", err)
	}
	return nil
}

func (r *ConversationRepo) GetSummary(ctx context.Context, conversationID string) (*domain.ConversationSummary, error) {
	query := `
		SELECT id, conversation_id, summary, last_message_id, created_at
		FROM conversation_summaries
		WHERE conversation_id = $1
	`
	s := &domain.ConversationSummary{}
	err := r.db.QueryRowContext(ctx, query, conversationID).Scan(&s.ID, &s.ConversationID, &s.Summary, &s.LastMessageID, &s.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil // No summary yet is valid
		}
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to get conversation summary", err)
	}
	return s, nil
}

// MemoryRepo implements domain.MemoryRepository
type MemoryRepo struct {
	db *DB
}

func NewMemoryRepo(db *DB) *MemoryRepo {
	return &MemoryRepo{db: db}
}

func (r *MemoryRepo) UpsertMemory(ctx context.Context, mem *domain.UserMemory) error {
	if mem.ID == "" {
		mem.ID = uuid.New().String()
	}
	now := time.Now().UTC()
	mem.CreatedAt = now
	mem.UpdatedAt = now

	query := `
		INSERT INTO user_memory (id, user_id, category, key, value, confidence, source_conversation_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (user_id, key)
		DO UPDATE SET category = EXCLUDED.category, value = EXCLUDED.value, confidence = EXCLUDED.confidence,
		              source_conversation_id = EXCLUDED.source_conversation_id, updated_at = EXCLUDED.updated_at
	`
	_, err := r.db.ExecContext(ctx, query, mem.ID, mem.UserID, mem.Category, mem.Key, mem.Value, mem.Confidence, mem.SourceConversationID, mem.CreatedAt, mem.UpdatedAt)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to upsert user memory", err)
	}
	return nil
}

func (r *MemoryRepo) GetUserMemory(ctx context.Context, userID string) ([]domain.UserMemory, error) {
	query := `
		SELECT id, user_id, category, key, value, confidence, source_conversation_id, created_at, updated_at
		FROM user_memory
		WHERE user_id = $1
		ORDER BY category ASC, updated_at DESC
	`
	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "failed to query user memory", err)
	}
	defer rows.Close()

	var memories []domain.UserMemory
	for rows.Next() {
		var m domain.UserMemory
		if err := rows.Scan(&m.ID, &m.UserID, &m.Category, &m.Key, &m.Value, &m.Confidence, &m.SourceConversationID, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, domain.WrapError(domain.ErrCodeInternal, "failed to scan user memory", err)
		}
		memories = append(memories, m)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.WrapError(domain.ErrCodeInternal, "error iterating user memory", err)
	}
	return memories, nil
}

func (r *MemoryRepo) DeleteMemory(ctx context.Context, memoryID, userID string) error {
	query := `DELETE FROM user_memory WHERE id = $1 AND user_id = $2`
	res, err := r.db.ExecContext(ctx, query, memoryID, userID)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to delete memory", err)
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// AIUsageRepo implements domain.AIUsageRepository
type AIUsageRepo struct {
	db *DB
}

func NewAIUsageRepo(db *DB) *AIUsageRepo {
	return &AIUsageRepo{db: db}
}

func (r *AIUsageRepo) RecordUsage(ctx context.Context, userID, modelName string, neurons int) error {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	id := uuid.New().String()
	now := time.Now().UTC()

	query := `
		INSERT INTO ai_usage (id, user_id, usage_date, model_name, neurons_used, request_count, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 1, $6, $7)
		ON CONFLICT (user_id, usage_date, model_name)
		DO UPDATE SET neurons_used = ai_usage.neurons_used + EXCLUDED.neurons_used,
		              request_count = ai_usage.request_count + 1,
		              updated_at = EXCLUDED.updated_at
	`
	_, err := r.db.ExecContext(ctx, query, id, userID, today, modelName, neurons, now, now)
	if err != nil {
		return domain.WrapError(domain.ErrCodeInternal, "failed to record ai usage", err)
	}
	return nil
}

func (r *AIUsageRepo) GetUserDailyUsage(ctx context.Context, userID string, date time.Time) (int, error) {
	day := date.UTC().Truncate(24 * time.Hour)
	query := `
		SELECT COALESCE(SUM(neurons_used), 0)
		FROM ai_usage
		WHERE user_id = $1 AND usage_date = $2
	`
	var total int
	err := r.db.QueryRowContext(ctx, query, userID, day).Scan(&total)
	if err != nil {
		return 0, domain.WrapError(domain.ErrCodeInternal, "failed to query user daily usage", err)
	}
	return total, nil
}

func (r *AIUsageRepo) GetGlobalDailyUsage(ctx context.Context, date time.Time) (int, error) {
	day := date.UTC().Truncate(24 * time.Hour)
	query := `
		SELECT COALESCE(SUM(neurons_used), 0)
		FROM ai_usage
		WHERE usage_date = $1
	`
	var total int
	err := r.db.QueryRowContext(ctx, query, day).Scan(&total)
	if err != nil {
		return 0, domain.WrapError(domain.ErrCodeInternal, "failed to query global daily usage", err)
	}
	return total, nil
}
