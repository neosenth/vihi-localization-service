package jobs

import (
	"context"
	"encoding/json"
	"fmt"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/service"
	natsgo "github.com/nats-io/nats.go"
)

type TextProcessor struct {
	localization *service.LocalizationService
}

func NewTextProcessor(localization *service.LocalizationService) *TextProcessor {
	return &TextProcessor{localization: localization}
}

func (p *TextProcessor) HandleUpsert(ctx context.Context, msg *natsgo.Msg) error {
	var event models.TextUpsertEvent
	if err := decodeCloudEventData(msg.Data, &event); err != nil {
		return err
	}
	resource, err := p.localization.UpsertTextResource(ctx, event)
	if err != nil {
		return err
	}
	return p.localization.TranslateResource(ctx, resource)
}

func (p *TextProcessor) HandleDelete(ctx context.Context, msg *natsgo.Msg) error {
	var event models.TextDeleteEvent
	if err := decodeCloudEventData(msg.Data, &event); err != nil {
		return err
	}
	return p.localization.DeleteTextResource(ctx, event.TextResourceKey)
}

func decodeCloudEventData(data []byte, dest any) error {
	var envelope models.CloudEventEnvelope
	if err := json.Unmarshal(data, &envelope); err == nil && len(envelope.Data) > 0 {
		if err := json.Unmarshal(envelope.Data, dest); err != nil {
			return fmt.Errorf("decode cloudevent data: %w", err)
		}
		return nil
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return fmt.Errorf("decode event payload: %w", err)
	}
	return nil
}
