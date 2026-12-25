package events

import (
	"sync"
	"testing"
	"time"
)

func TestSubscriptionLimits(t *testing.T) {
	h := NewHub(maxClientsPerUser+1, 0)
	for range maxClientsPerUser {
		if _, err := h.Subscribe("a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.Subscribe("a"); err == nil {
		t.Error("per-user limit not enforced")
	}
	b, err := h.Subscribe("b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Subscribe("c"); err == nil {
		t.Error("global limit not enforced")
	}
	h.Unsubscribe(b)
	h.Unsubscribe(b)
	if _, err := h.Subscribe("c"); err != nil {
		t.Error("slot was not released")
	}
}

func TestSlowClientIsDropped(t *testing.T) {
	h := NewHub(5, 0)
	slow, _ := h.Subscribe("a")
	for range clientBuffer + 1 {
		h.Publish(HostStatus, 1)
	}
	if h.Count() != 0 {
		t.Fatal("slow client still connected")
	}
	n := 0
	for range slow.C {
		n++
	}
	if n != clientBuffer {
		t.Errorf("drained %d", n)
	}
}

func TestMetricHintsAreRateLimited(t *testing.T) {
	h := NewHub(5, 5*time.Second)
	c, _ := h.Subscribe("a")
	now := time.Now()
	for i := range 100 {
		h.NotifyMetrics(now.Add(time.Duration(i) * 100 * time.Millisecond)) // ten seconds of traffic
	}
	if len(c.C) != 2 {
		t.Errorf("got %d hints, want 2", len(c.C))
	}
}

func TestConcurrentUse(t *testing.T) {
	h := NewHub(100, 0)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			c, err := h.Subscribe(string(rune('a' + i)))
			if err != nil {
				return
			}
			h.Publish(AlertChanged, i)
			h.NotifyMetrics(time.Now())
			h.Unsubscribe(c)
		})
	}
	wg.Go(h.Close)
	wg.Wait()
	if h.Count() != 0 {
		t.Errorf("%d clients leaked", h.Count())
	}
}
