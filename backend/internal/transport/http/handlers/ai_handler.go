package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/Amirh2006/Oryn/backend/internal/domain"
	"github.com/Amirh2006/Oryn/backend/internal/platform/ai/agent"
	"github.com/Amirh2006/Oryn/backend/internal/transport/http/middleware"
	"github.com/Amirh2006/Oryn/backend/internal/transport/http/response"
	"github.com/Amirh2006/Oryn/backend/internal/usecase"
	"github.com/gin-gonic/gin"
)

type AIHandler struct {
	usecase *usecase.AIUsecase
}

func NewAIHandler(u *usecase.AIUsecase) *AIHandler {
	return &AIHandler{usecase: u}
}

type ChatRequestPayload struct {
	ConversationID string `json:"conversationId"`
	Message        string `json:"message" binding:"required"`
}

// ChatStream handles POST /api/v1/ai/chat with Server-Sent Events (SSE) streaming
func (h *AIHandler) ChatStream(c *gin.Context) {
	var req ChatRequestPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, domain.ErrCodeValidation, "invalid chat request body", err.Error())
		return
	}

	userID := c.GetString(middleware.UserIDKey)

	// Set SSE HTTP response headers
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("Transfer-Encoding", "chunked")

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		response.Error(c, http.StatusInternalServerError, domain.ErrCodeInternal, "streaming unsupported by response writer", nil)
		return
	}

	// Immediate context cancellation propagation
	ctx := c.Request.Context()

	sendSSE := func(event agent.AgentEvent) {
		eventData, err := json.Marshal(event)
		if err != nil {
			return
		}

		select {
		case <-ctx.Done():
			return
		default:
			_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event.Type, string(eventData))
			flusher.Flush()
		}
	}

	streamReq := &usecase.ChatStreamRequest{
		UserID:         userID,
		ConversationID: req.ConversationID,
		Message:        req.Message,
		StreamCallback: sendSSE,
	}

	if err := h.usecase.ChatStream(ctx, streamReq); err != nil {
		sendSSE(agent.AgentEvent{
			Type:    agent.EventError,
			Content: err.Error(),
		})
	}
}

// GetConversations handles GET /api/v1/ai/conversations
func (h *AIHandler) GetConversations(c *gin.Context) {
	userID := c.GetString(middleware.UserIDKey)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))

	convs, err := h.usecase.GetUserConversations(c.Request.Context(), userID, limit, offset)
	if err != nil {
		response.HandleError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, convs)
}

// GetConversationDetails handles GET /api/v1/ai/conversations/:id
func (h *AIHandler) GetConversationDetails(c *gin.Context) {
	userID := c.GetString(middleware.UserIDKey)
	convID := c.Param("id")

	conv, messages, err := h.usecase.GetConversationDetails(c.Request.Context(), convID, userID)
	if err != nil {
		response.HandleError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, gin.H{
		"conversation": conv,
		"messages":     messages,
	})
}

// DeleteConversation handles DELETE /api/v1/ai/conversations/:id
func (h *AIHandler) DeleteConversation(c *gin.Context) {
	userID := c.GetString(middleware.UserIDKey)
	convID := c.Param("id")

	if err := h.usecase.DeleteConversation(c.Request.Context(), convID, userID); err != nil {
		response.HandleError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, gin.H{"message": "conversation deleted successfully"})
}

// GetMemory handles GET /api/v1/ai/memory
func (h *AIHandler) GetMemory(c *gin.Context) {
	userID := c.GetString(middleware.UserIDKey)

	memories, err := h.usecase.GetUserMemory(c.Request.Context(), userID)
	if err != nil {
		response.HandleError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, memories)
}

// DeleteMemory handles DELETE /api/v1/ai/memory/:id
func (h *AIHandler) DeleteMemory(c *gin.Context) {
	userID := c.GetString(middleware.UserIDKey)
	memoryID := c.Param("id")

	if err := h.usecase.DeleteMemory(c.Request.Context(), memoryID, userID); err != nil {
		response.HandleError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, gin.H{"message": "memory deleted successfully"})
}

// GetUsage handles GET /api/v1/ai/usage
func (h *AIHandler) GetUsage(c *gin.Context) {
	userID := c.GetString(middleware.UserIDKey)

	used, cap, err := h.usecase.GetUserDailyUsage(c.Request.Context(), userID)
	if err != nil {
		response.HandleError(c, err)
		return
	}

	response.JSON(c, http.StatusOK, gin.H{
		"neuronsUsed": used,
		"dailyCap":    cap,
	})
}
