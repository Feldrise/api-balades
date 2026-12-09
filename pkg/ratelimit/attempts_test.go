package ratelimit_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"feldrise.com/balade/pkg/clock"
	"feldrise.com/balade/pkg/ratelimit"
)

// Concurrent attempts near the limit must not all slip through: admitting an
// attempt and counting it are one step.
func TestAdmitLetsNoMoreThanTheLimitThroughConcurrently(t *testing.T) {
	limiter := ratelimit.NewAttemptLimiter(clock.Real(), 3, time.Hour)

	var admitted atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if limiter.Admit("ip:203.0.113.7") {
				admitted.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := admitted.Load(); got != 3 {
		t.Fatalf("admitted %d attempts, want 3", got)
	}
	if !limiter.Blocked("ip:203.0.113.7") {
		t.Fatal("the key should be blocked once its attempts are used up")
	}
	if !limiter.Admit("ip:198.51.100.1") {
		t.Fatal("another key should still be admitted")
	}
}
