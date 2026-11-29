package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type dummyTool struct{}

func (d *dummyTool) Name() string        { return "dummy_tool" }
func (d *dummyTool) Description() string { return "A test tool" }
func (d *dummyTool) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object"}
}
func (d *dummyTool) Execute(ctx context.Context, userID string, raw json.RawMessage) (interface{}, error) {
	return map[string]string{"status": "ok"}, nil
}

func TestToolRegistry(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&dummyTool{})

	tool, ok := reg.Get("dummy_tool")
	require.True(t, ok)
	assert.Equal(t, "dummy_tool", tool.Name())

	defs := reg.ToDefinitions()
	require.Len(t, defs, 1)
	assert.Equal(t, "dummy_tool", defs[0].Function.Name)

	_, ok = reg.Get("non_existent")
	assert.False(t, ok)
}
