package cloudflare

import (
	"errors"
	"fmt"

	"github.com/Amirh2006/Oryn/backend/internal/config"
)

// ModelRole designates the cognitive specialization of an AI model
type ModelRole string

const (
	ModelRoleMain        ModelRole = "main"        // Deep reasoning, multi-turn synthesis & native tool execution
	ModelRoleLightweight ModelRole = "lightweight" // Intent routing, summarization, memory extraction
	ModelRoleAdvanced    ModelRole = "advanced"    // Extensible slot for future high-tier models
)

// ModelRouter manages model selection and tier dispatching
type ModelRouter interface {
	GetModelName(role ModelRole) (string, error)
	RegisterModel(role ModelRole, modelName string)
}

type DefaultModelRouter struct {
	models map[ModelRole]string
}

// NewModelRouter constructs a ModelRouter pre-configured with active tiers
func NewModelRouter(cfg config.CloudflareConfig) *DefaultModelRouter {
	mainModel := cfg.MainModel
	if mainModel == "" {
		mainModel = "@cf/meta/llama-3.1-8b-instruct"
	}

	lightModel := cfg.LightModel
	if lightModel == "" {
		lightModel = "@cf/meta/llama-3.1-8b-instruct-fast"
	}

	r := &DefaultModelRouter{
		models: make(map[ModelRole]string),
	}
	r.models[ModelRoleMain] = mainModel
	r.models[ModelRoleLightweight] = lightModel

	return r
}

func (r *DefaultModelRouter) GetModelName(role ModelRole) (string, error) {
	name, ok := r.models[role]
	if !ok || name == "" {
		// Fallback to Main if available
		if fallback, hasMain := r.models[ModelRoleMain]; hasMain && fallback != "" {
			return fallback, nil
		}
		return "", fmt.Errorf("no model registered for role: %s", role)
	}
	return name, nil
}

func (r *DefaultModelRouter) RegisterModel(role ModelRole, modelName string) {
	if modelName != "" {
		r.models[role] = modelName
	}
}

var ErrModelNotFound = errors.New("ai model not found for specified role")
