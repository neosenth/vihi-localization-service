package nats

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/neosenth/vihi-localization-service/internal/config"
	natsgo "github.com/nats-io/nats.go"
)

type MessageHandler func(context.Context, *natsgo.Msg) error

type pullSubscription interface {
	Fetch(batch int, opts ...natsgo.PullOpt) ([]*natsgo.Msg, error)
}

type Consumer struct {
	nc  *natsgo.Conn
	js  natsgo.JetStreamContext
	cfg config.NATSConfig
}

func NewConsumer(cfg config.NATSConfig) (*Consumer, error) {
	if len(cfg.Servers) == 0 {
		return &Consumer{cfg: cfg}, nil
	}
	natsOpts := []natsgo.Option{natsgo.Name("vihi-localization-worker")}
	if token := strings.TrimSpace(cfg.AuthToken); token != "" {
		natsOpts = append(natsOpts, natsgo.Token(token))
	}
	nc, err := natsgo.Connect(strings.Join(cfg.Servers, ","), natsOpts...)
	if err != nil {
		return nil, fmt.Errorf("connect nats: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("jetstream context: %w", err)
	}
	return &Consumer{nc: nc, js: js, cfg: cfg}, nil
}

func (c *Consumer) Enabled() bool {
	return c != nil && c.js != nil
}

func (c *Consumer) Close() {
	if c != nil && c.nc != nil {
		c.nc.Close()
	}
}

func (c *Consumer) Publish(ctx context.Context, subject string, payload []byte, header natsgo.Header) error {
	if !c.Enabled() {
		return nil
	}
	msg := &natsgo.Msg{
		Subject: subject,
		Data:    payload,
		Header:  header,
	}
	if _, err := c.js.PublishMsg(msg, natsgo.Context(ctx)); err != nil {
		return fmt.Errorf("publish %s: %w", subject, err)
	}
	return nil
}

func (c *Consumer) Run(ctx context.Context, subject, durableSuffix string, handler MessageHandler) error {
	if !c.Enabled() {
		<-ctx.Done()
		return nil
	}
	durable := strings.Trim(c.cfg.Durable+"-"+durableSuffix, "-")
	stream, err := streamForSubject(subject)
	if err != nil {
		return err
	}
	ackWait := c.cfg.AckWait
	if ackWait <= 0 {
		ackWait = 30 * time.Second
	}
	sub, err := c.js.PullSubscribe(
		subject,
		durable,
		natsgo.BindStream(stream),
		natsgo.ManualAck(),
		natsgo.AckWait(ackWait),
	)
	if err != nil {
		return fmt.Errorf("subscribe %s: %w", subject, err)
	}
	log.Printf("localization consumer subscribed subject=%s durable=%s stream=%s", subject, durable, stream)
	return c.runPullLoop(ctx, subject, sub, handler)
}

func (c *Consumer) runPullLoop(ctx context.Context, subject string, sub pullSubscription, handler MessageHandler) error {
	batchSize := c.cfg.PullBatchSize
	if batchSize <= 0 {
		batchSize = 1
	}
	concurrency := c.concurrencyForSubject(subject)
	if batchSize > concurrency {
		batchSize = concurrency
	}
	fetchTimeout := c.cfg.FetchTimeout
	if fetchTimeout <= 0 {
		fetchTimeout = 5 * time.Second
	}
	slots := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		reserved := reserveSlots(ctx, slots, batchSize)
		if reserved == 0 {
			return nil
		}
		fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
		msgs, err := sub.Fetch(reserved, natsgo.Context(fetchCtx))
		cancel()
		if err != nil {
			releaseSlots(slots, reserved)
			if errorsIsTimeout(err) {
				continue
			}
			return fmt.Errorf("fetch %s: %w", subject, err)
		}
		if len(msgs) == 0 {
			releaseSlots(slots, reserved)
			continue
		}
		if len(msgs) < reserved {
			releaseSlots(slots, reserved-len(msgs))
		}
		for _, msg := range msgs {
			wg.Add(1)
			go c.processMessage(ctx, subject, msg, handler, slots, &wg)
		}
	}
}

func (c *Consumer) processMessage(ctx context.Context, subject string, msg *natsgo.Msg, handler MessageHandler, slots chan struct{}, wg *sync.WaitGroup) {
	defer wg.Done()
	defer releaseSlots(slots, 1)
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("localization handler panicked subject=%s panic=%v", subject, recovered)
			_ = msg.Nak()
		}
	}()
	if err := c.handleMessage(ctx, msg, handler); err != nil {
		log.Printf("localization handler failed subject=%s error=%v", subject, err)
		_ = msg.Nak()
		return
	}
	_ = msg.Ack()
}

func (c *Consumer) handleMessage(ctx context.Context, msg *natsgo.Msg, handler MessageHandler) error {
	progressInterval := c.cfg.AckProgressInterval
	if progressInterval <= 0 {
		progressInterval = 10 * time.Second
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				_ = msg.InProgress()
			}
		}
	}()
	return handler(ctx, msg)
}

func (c *Consumer) concurrencyForSubject(subject string) int {
	switch strings.TrimSpace(subject) {
	case strings.TrimSpace(c.cfg.TextUpsertSubject):
		return positiveOrDefault(c.cfg.TextUpsertConcurrency, 1)
	case strings.TrimSpace(c.cfg.TextDeleteSubject):
		return positiveOrDefault(c.cfg.TextDeleteConcurrency, 1)
	case strings.TrimSpace(c.cfg.SubtitleRequestSubject):
		return positiveOrDefault(c.cfg.SubtitleConcurrency, 1)
	default:
		return 1
	}
}

func reserveSlots(ctx context.Context, slots chan struct{}, max int) int {
	if max <= 0 {
		max = 1
	}
	reserved := 0
	select {
	case slots <- struct{}{}:
		reserved++
	case <-ctx.Done():
		return 0
	}
	for reserved < max {
		select {
		case slots <- struct{}{}:
			reserved++
		default:
			return reserved
		}
	}
	return reserved
}

func releaseSlots(slots chan struct{}, count int) {
	for i := 0; i < count; i++ {
		select {
		case <-slots:
		default:
			return
		}
	}
}

func positiveOrDefault(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

func errorsIsTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, natsgo.ErrTimeout) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "no messages")
}

func streamForSubject(subject string) (string, error) {
	switch strings.TrimSpace(subject) {
	case "vihi.localization.text.upserted.v1",
		"vihi.localization.text.deleted.v1",
		"vihi.localization.subtitles.requested.v1":
		return "LOCALIZATION_WORK", nil
	case "vihi.user.events.v1":
		return "USER_CHAT_EVENTS", nil
	default:
		return "", fmt.Errorf("unknown stream for subject %q", subject)
	}
}
