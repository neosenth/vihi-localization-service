package nats

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	natsgo "github.com/nats-io/nats.go"
)

type MessageHandler func(context.Context, *natsgo.Msg) error

type Consumer struct {
	nc  *natsgo.Conn
	js  natsgo.JetStreamContext
	cfg config.NATSConfig
}

func NewConsumer(cfg config.NATSConfig) (*Consumer, error) {
	if len(cfg.Servers) == 0 {
		return &Consumer{cfg: cfg}, nil
	}
	nc, err := natsgo.Connect(strings.Join(cfg.Servers, ","), natsgo.Token(cfg.AuthToken), natsgo.Name("vihi-localization-worker"))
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
	batchSize := c.cfg.PullBatchSize
	if batchSize <= 0 {
		batchSize = 1
	}
	fetchTimeout := c.cfg.FetchTimeout
	if fetchTimeout <= 0 {
		fetchTimeout = 5 * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
		msgs, err := sub.Fetch(batchSize, natsgo.Context(fetchCtx))
		cancel()
		if err != nil {
			if errorsIsTimeout(err) {
				continue
			}
			return fmt.Errorf("fetch %s: %w", subject, err)
		}
		for _, msg := range msgs {
			if err := c.handleMessage(ctx, msg, handler); err != nil {
				log.Printf("localization handler failed subject=%s error=%v", subject, err)
				_ = msg.Nak()
				continue
			}
			_ = msg.Ack()
		}
	}
}

func (c *Consumer) handleMessage(ctx context.Context, msg *natsgo.Msg, handler MessageHandler) error {
	progressInterval := c.cfg.AckProgressInterval
	if progressInterval <= 0 {
		progressInterval = 10 * time.Second
	}
	done := make(chan struct{})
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
	err := handler(ctx, msg)
	close(done)
	return err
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
	default:
		return "", fmt.Errorf("unknown stream for subject %q", subject)
	}
}
