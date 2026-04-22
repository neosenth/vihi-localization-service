package jobs

import (
	"context"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/service"
	natsgo "github.com/nats-io/nats.go"
)

type SubtitleProcessor struct {
	subtitles *service.SubtitleService
}

func NewSubtitleProcessor(subtitles *service.SubtitleService) *SubtitleProcessor {
	return &SubtitleProcessor{subtitles: subtitles}
}

func (p *SubtitleProcessor) HandleRequest(ctx context.Context, msg *natsgo.Msg) error {
	var event models.SubtitleRequestEvent
	if err := decodeCloudEventData(msg.Data, &event); err != nil {
		return err
	}
	job, err := p.subtitles.RequestJob(ctx, event)
	if err != nil {
		return err
	}
	return p.subtitles.ProcessJob(ctx, job)
}
