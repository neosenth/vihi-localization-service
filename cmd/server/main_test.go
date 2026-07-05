package main

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestWaitGroupWithTimeoutCompletes(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		time.Sleep(10 * time.Millisecond)
		wg.Done()
	}()
	if !waitGroupWithTimeout(&wg, 2*time.Second) {
		t.Fatal("expected wait to complete before timeout")
	}
}

func TestWaitGroupWithTimeoutTimesOut(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1) // never Done: simulates a consumer stuck in-flight
	defer wg.Done()
	start := time.Now()
	if waitGroupWithTimeout(&wg, 20*time.Millisecond) {
		t.Fatal("expected wait to time out")
	}
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Fatalf("returned before the timeout elapsed: %s", elapsed)
	}
}

func TestReportFatalDeliversFirstError(t *testing.T) {
	fatal := make(chan error, 1)
	first := errors.New("consumer stopped")
	reportFatal(fatal, first)
	select {
	case got := <-fatal:
		if !errors.Is(got, first) {
			t.Fatalf("got %v, want %v", got, first)
		}
	default:
		t.Fatal("expected error on fatal channel")
	}
}

func TestReportFatalNeverBlocksWhenFull(t *testing.T) {
	fatal := make(chan error, 1)
	reportFatal(fatal, errors.New("first"))

	done := make(chan struct{})
	go func() {
		// Channel is full; this must drop the error instead of blocking.
		reportFatal(fatal, errors.New("second"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reportFatal blocked on a full channel")
	}
}
