package crawler

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestHostPacingIsSharedAcrossClonedClientRequests(t *testing.T) {
	client := withHostPacing(&http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errPacingProbe
	})}, 40*time.Millisecond)
	start := time.Now()
	for i := 0; i < 2; i++ {
		req, err := http.NewRequest(http.MethodGet, "http://example.test/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Transport.RoundTrip(req); !errors.Is(err, errPacingProbe) {
			t.Fatalf("transport error = %v, want pacing probe", err)
		}
	}
	if elapsed := time.Since(start); elapsed < 35*time.Millisecond {
		t.Fatalf("same-host requests were not paced: elapsed %v", elapsed)
	}
}

func TestHostPacingCancellationReleasesWaiter(t *testing.T) {
	pacer := &hostPacedTransport{delay: time.Hour, next: map[string]time.Time{"example.test": time.Now().Add(time.Hour)}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := pacer.wait(ctx, "example.test"); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait error = %v, want context canceled", err)
	}
}

var errPacingProbe = errors.New("round trip reached")

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
