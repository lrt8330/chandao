package application

import (
	"errors"
	"testing"
	"time"
)

func TestRetryIntervalBacksOffErrors(t *testing.T) {
	poll := 30 * time.Second
	if got := retryInterval(poll, nil); got != poll {
		t.Fatalf("success retry interval = %v, want %v", got, poll)
	}
	if got := retryInterval(poll, errors.New("network")); got != time.Minute {
		t.Fatalf("network retry interval = %v, want 1m", got)
	}
	if got := retryInterval(poll, ErrSnapshotTooLarge); got != 5*time.Minute {
		t.Fatalf("resource retry interval = %v, want 5m", got)
	}
}
