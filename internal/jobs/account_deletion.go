package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/storage"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	natsgo "github.com/nats-io/nats.go"
)

const (
	accountDeletionPurgeRequested   = "vihi.user.account_deletion.purge_requested"
	accountDeletionCleanupCompleted = "vihi.user.account_deletion.cleanup_completed"
)

type AccountDeletionPublisher interface {
	Publish(ctx context.Context, subject string, payload []byte, header natsgo.Header) error
}

type AccountDeletionProcessor struct {
	db        *sqlx.DB
	storage   *storage.MediaStorage
	publisher AccountDeletionPublisher
	subject   string
}

func NewAccountDeletionProcessor(db *sqlx.DB, storage *storage.MediaStorage, publisher AccountDeletionPublisher, subject string) *AccountDeletionProcessor {
	return &AccountDeletionProcessor{
		db:        db,
		storage:   storage,
		publisher: publisher,
		subject:   subject,
	}
}

func (p *AccountDeletionProcessor) Handle(ctx context.Context, msg *natsgo.Msg) error {
	var envelope struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(msg.Data, &envelope); err != nil {
		return err
	}
	if envelope.Type != accountDeletionPurgeRequested {
		return nil
	}
	var payload struct {
		UserID        string `json:"user_id"`
		DeletionJobID string `json:"deletion_job_id"`
	}
	if err := json.Unmarshal(envelope.Data, &payload); err != nil {
		return err
	}
	userID, err := uuid.Parse(payload.UserID)
	if err != nil {
		return fmt.Errorf("parse user_id: %w", err)
	}
	jobID, err := uuid.Parse(payload.DeletionJobID)
	if err != nil {
		return fmt.Errorf("parse deletion_job_id: %w", err)
	}
	if err := p.cleanup(ctx, userID.String()); err != nil {
		return err
	}
	return p.publishCompleted(ctx, userID, jobID)
}

type subtitleObject struct {
	Bucket string `db:"storage_bucket"`
	Key    string `db:"storage_key"`
}

type stagingObject struct {
	VideoID        string `db:"video_id"`
	SourceMediaKey string `db:"source_media_key"`
}

func (p *AccountDeletionProcessor) cleanup(ctx context.Context, userID string) error {
	var objects []subtitleObject
	if err := p.db.SelectContext(ctx, &objects, `
		SELECT storage_bucket, storage_key
		FROM subtitle_tracks
		WHERE subtitle_job_id IN (SELECT id FROM subtitle_jobs WHERE user_id = $1)
	`, userID); err != nil {
		return err
	}
	var stagingObjects []stagingObject
	if err := p.db.SelectContext(ctx, &stagingObjects, `
		SELECT video_id, source_media_key
		FROM subtitle_jobs
		WHERE user_id = $1
	`, userID); err != nil {
		return err
	}
	if p.storage != nil {
		for _, object := range objects {
			if err := p.storage.DeleteObject(ctx, object.Bucket, object.Key); err != nil {
				return err
			}
		}
		for _, object := range stagingObjects {
			stagingKey := filepath.ToSlash(filepath.Join("speech-input", object.VideoID, filepath.Base(object.SourceMediaKey)))
			if err := p.storage.DeleteGCSObject(ctx, stagingKey); err != nil {
				return err
			}
		}
	}
	_, err := p.db.ExecContext(ctx, `DELETE FROM subtitle_jobs WHERE user_id = $1`, userID)
	return err
}

func (p *AccountDeletionProcessor) publishCompleted(ctx context.Context, userID, jobID uuid.UUID) error {
	if p.publisher == nil || p.subject == "" {
		return nil
	}
	eventID := uuid.NewString()
	aggregateKey := "account_deletion:" + jobID.String()
	data, err := json.Marshal(map[string]any{
		"event_id":        eventID,
		"aggregate_key":   aggregateKey,
		"user_id":         userID.String(),
		"deletion_job_id": jobID.String(),
		"service_name":    "localization",
		"completed_at":    time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{
		"specversion": "1.0",
		"type":        accountDeletionCleanupCompleted,
		"source":      "/services/localization-service",
		"id":          eventID,
		"time":        time.Now().UTC().Format(time.RFC3339Nano),
		"data":        json.RawMessage(data),
	})
	if err != nil {
		return err
	}
	return p.publisher.Publish(ctx, p.subject, body, natsgo.Header{
		"X-Message-Key": []string{aggregateKey},
		"Nats-Msg-Id":   []string{eventID},
	})
}
