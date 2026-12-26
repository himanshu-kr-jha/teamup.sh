package apikeys

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MaxToolCallsPerKey is how many tool calls one key may have running at once.
// An agent works through its calls one or two at a time; anything that sends
// more at once is a loop gone wrong or a leaked key, and each call holds
// database connections while it runs.
const MaxToolCallsPerKey = 4

// keySlots counts the tool calls each key has running.
type keySlots struct {
	mu      sync.Mutex
	running map[uuid.UUID]int
}

// take claims one of key's slots, and answers how to give it back, or false
// when every slot is taken.
func (s *keySlots) take(key uuid.UUID) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running = map[uuid.UUID]int{}
	}
	if s.running[key] >= MaxToolCallsPerKey {
		return nil, false
	}
	s.running[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.running[key]--; s.running[key] <= 0 {
				delete(s.running, key)
			}
		})
	}, true
}

type toolHandler[In any] = func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, any, error)

// bounded runs a tool only while its key has a slot free, and says so plainly
// when it has none, rather than queueing work nobody may be waiting for.
func bounded[In any](m *MCP, h toolHandler[In]) toolHandler[In] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		c, err := callerOf(req)
		if err != nil {
			return nil, nil, err
		}
		release, ok := m.slots.take(c.key.ID)
		if !ok {
			return nil, nil, fmt.Errorf("this API key already has %d tool calls running at once; wait for one to finish and try again", MaxToolCallsPerKey)
		}
		defer release()
		return h(ctx, req, in)
	}
}
