package relay

import (
	"context"
	"math"
	"sync"
	"time"
)

type bandwidthLimiter struct {
	bytesPerSecond float64
	mu             sync.Mutex
	next           time.Time
}

func newBandwidthLimiter(bytesPerSecond float64) *bandwidthLimiter {
	return &bandwidthLimiter{bytesPerSecond: bytesPerSecond}
}

// Wait reserves a place in the shared send schedule for n bytes.
func (l *bandwidthLimiter) Wait(ctx context.Context, n int) error {
	if l.bytesPerSecond <= 0 || math.IsNaN(l.bytesPerSecond) || n <= 0 {
		return nil
	}

	nanos := math.Ceil(float64(n) / l.bytesPerSecond * float64(time.Second))
	duration := time.Duration(math.MaxInt64)
	if nanos < float64(math.MaxInt64) {
		duration = time.Duration(nanos)
		if duration < time.Nanosecond {
			duration = time.Nanosecond
		}
	}

	l.mu.Lock()
	now := time.Now()
	start := l.next
	if start.Before(now) {
		start = now
	}
	wait := time.Until(start)
	l.next = start.Add(duration)
	l.mu.Unlock()

	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
