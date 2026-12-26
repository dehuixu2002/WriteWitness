package proposal

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
)

type record struct{ identity, payload, handle string }
type memory struct {
	mu    sync.Mutex
	slots map[slot]record
}

// NewMemory is for the scripted, single-process proposal demo.
func NewMemory() Store { return &memory{slots: make(map[slot]record)} }

func (m *memory) createOrRead(ctx context.Context, b binding, payload string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if r, ok := m.slots[b.slot]; ok {
		if b.identity != r.identity || r.payload != payload {
			return "", ErrMismatch
		}
		return r.handle, nil
	}
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	handle := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	m.slots[b.slot] = record{b.identity, payload, handle}
	return handle, nil
}

func (m *memory) lookup(ctx context.Context, b binding, handle string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	r, ok := m.slots[b.slot]
	if !ok || r.identity != b.identity || r.handle != handle {
		return "", ErrUnavailable
	}
	return "PENDING", nil
}
