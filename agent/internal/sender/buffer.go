package sender

import "sync"

// Buffer is a bounded FIFO of undelivered batches. When full it evicts the
// oldest batch: during an outage recent data is worth more.
type Buffer struct {
	mu      sync.Mutex
	items   []Batch
	max     int
	dropped uint64
	ready   chan struct{}
}

// NewBuffer holds at most max batches.
func NewBuffer(max int) *Buffer { return &Buffer{max: max, ready: make(chan struct{}, 1)} }

// Push appends a batch and reports whether an old one had to be evicted.
func (b *Buffer) Push(x Batch) (evicted bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) >= b.max {
		b.items[0] = Batch{} // release its memory
		b.items = b.items[1:]
		b.dropped++
		evicted = true
	}
	b.items = append(b.items, x)
	select {
	case b.ready <- struct{}{}:
	default:
	}
	return evicted
}

// Peek returns the oldest batch without removing it.
func (b *Buffer) Peek() (Batch, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) == 0 {
		return Batch{}, false
	}
	return b.items[0], true
}

// Remove deletes x if it is still the oldest batch; it may have been evicted
// while it was being sent.
func (b *Buffer) Remove(x Batch) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) > 0 && b.items[0].CollectedAt.Equal(x.CollectedAt) {
		b.items[0] = Batch{}
		b.items = b.items[1:]
	}
}

// Ready is signalled after a push.
func (b *Buffer) Ready() <-chan struct{} { return b.ready }

// Len returns the number of waiting batches.
func (b *Buffer) Len() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.items) }

// Dropped returns how many batches were evicted.
func (b *Buffer) Dropped() uint64 { b.mu.Lock(); defer b.mu.Unlock(); return b.dropped }
