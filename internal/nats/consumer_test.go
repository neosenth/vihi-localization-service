package nats

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	natsgo "github.com/nats-io/nats.go"
)

type fakePullSubscription struct {
	mu       sync.Mutex
	messages []*natsgo.Msg
}

func (s *fakePullSubscription) Fetch(batch int, opts ...natsgo.PullOpt) ([]*natsgo.Msg, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.messages) == 0 {
		return nil, natsgo.ErrTimeout
	}
	if batch > len(s.messages) {
		batch = len(s.messages)
	}
	out := append([]*natsgo.Msg(nil), s.messages[:batch]...)
	s.messages = s.messages[batch:]
	return out, nil
}

func TestRunPullLoopRespectsSubjectConcurrency(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	consumer := &Consumer{cfg: config.NATSConfig{
		SubtitleRequestSubject: "vihi.localization.subtitles.requested.v1",
		PullBatchSize:          10,
		SubtitleConcurrency:    2,
		FetchTimeout:           time.Millisecond,
		AckProgressInterval:    time.Hour,
	}}
	sub := &fakePullSubscription{messages: []*natsgo.Msg{{}, {}, {}, {}, {}}}
	var inFlight int32
	var maxInFlight int32
	var processed int32
	errCh := make(chan error, 1)

	go func() {
		errCh <- consumer.runPullLoop(ctx, consumer.cfg.SubtitleRequestSubject, sub, func(ctx context.Context, msg *natsgo.Msg) error {
			current := atomic.AddInt32(&inFlight, 1)
			for {
				maxSeen := atomic.LoadInt32(&maxInFlight)
				if current <= maxSeen || atomic.CompareAndSwapInt32(&maxInFlight, maxSeen, current) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			atomic.AddInt32(&inFlight, -1)
			if atomic.AddInt32(&processed, 1) == 5 {
				cancel()
			}
			return nil
		})
	}()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("runPullLoop returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runPullLoop did not finish")
	}
	if got := atomic.LoadInt32(&processed); got != 5 {
		t.Fatalf("processed = %d, want 5", got)
	}
	if got := atomic.LoadInt32(&maxInFlight); got > 2 {
		t.Fatalf("max in-flight = %d, want <= 2", got)
	}
}

func TestRunPullLoopReleasesSlotAfterHandlerFailure(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	consumer := &Consumer{cfg: config.NATSConfig{
		TextUpsertSubject:     "vihi.localization.text.upserted.v1",
		PullBatchSize:         1,
		TextUpsertConcurrency: 1,
		FetchTimeout:          time.Millisecond,
		AckProgressInterval:   time.Hour,
	}}
	sub := &fakePullSubscription{messages: []*natsgo.Msg{{}, {}}}
	var processed int32
	errCh := make(chan error, 1)

	go func() {
		errCh <- consumer.runPullLoop(ctx, consumer.cfg.TextUpsertSubject, sub, func(ctx context.Context, msg *natsgo.Msg) error {
			if atomic.AddInt32(&processed, 1) == 1 {
				return context.DeadlineExceeded
			}
			cancel()
			return nil
		})
	}()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("runPullLoop returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runPullLoop did not finish; slot was likely not released after failure")
	}
	if got := atomic.LoadInt32(&processed); got != 2 {
		t.Fatalf("processed = %d, want 2", got)
	}
}

func TestConcurrencyForSubjectUsesSafeDefaults(t *testing.T) {
	t.Parallel()

	cfg := config.NATSConfig{
		TextUpsertSubject:      "text.upsert",
		TextDeleteSubject:      "text.delete",
		SubtitleRequestSubject: "subtitle.request",
		TextUpsertConcurrency:  0,
		TextDeleteConcurrency:  -1,
		SubtitleConcurrency:    3,
	}
	consumer := &Consumer{cfg: cfg}

	if got := consumer.concurrencyForSubject("text.upsert"); got != 1 {
		t.Fatalf("text upsert concurrency = %d, want 1", got)
	}
	if got := consumer.concurrencyForSubject("text.delete"); got != 1 {
		t.Fatalf("text delete concurrency = %d, want 1", got)
	}
	if got := consumer.concurrencyForSubject("subtitle.request"); got != 3 {
		t.Fatalf("subtitle concurrency = %d, want 3", got)
	}
	if got := consumer.concurrencyForSubject("unknown"); got != 1 {
		t.Fatalf("unknown concurrency = %d, want 1", got)
	}
}
