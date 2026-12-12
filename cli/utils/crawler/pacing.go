package crawler

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

type hostPacedTransport struct {
	base  http.RoundTripper
	delay time.Duration
	mu    sync.Mutex
	next  map[string]time.Time
}

func withHostPacing(client *http.Client, delay time.Duration) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	copy := *client
	base := copy.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	copy.Transport = &hostPacedTransport{base: base, delay: delay, next: make(map[string]time.Time)}
	return &copy
}

func (t *hostPacedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.wait(req.Context(), strings.ToLower(req.URL.Hostname())); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}

func (t *hostPacedTransport) wait(ctx context.Context, host string) error {
	now := time.Now()
	t.mu.Lock()
	for rememberedHost, deadline := range t.next {
		if !deadline.After(now) {
			delete(t.next, rememberedHost)
		}
	}
	next := t.next[host]
	start := now
	if next.After(start) {
		start = next
	}
	t.next[host] = start.Add(t.delay)
	t.mu.Unlock()

	if wait := time.Until(start); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
