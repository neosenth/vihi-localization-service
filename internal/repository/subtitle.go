package repository

import (
	"context"
	"database/sql"
	"fmt"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type SubtitleRepository struct {
	db *sqlx.DB
}

func NewSubtitleRepository(db *sqlx.DB) *SubtitleRepository {
	return &SubtitleRepository{db: db}
}

const subtitleJobColumns = `
id, video_id, user_id, source_media_bucket, source_media_key, detected_locale,
requested_locales, status, provider, failure_reason, created_at, updated_at`

const subtitleTrackColumns = `
id, subtitle_job_id, video_id, locale, is_source, file_format, storage_bucket,
storage_key, public_url, status, created_at, updated_at`

func (r *SubtitleRepository) UpsertJob(ctx context.Context, job *models.SubtitleJob) (*models.SubtitleJob, error) {
	var out models.SubtitleJob
	query := `
INSERT INTO subtitle_jobs (
  video_id, user_id, source_media_bucket, source_media_key, detected_locale,
  requested_locales, status, provider, failure_reason, created_at, updated_at
) VALUES (
  :video_id, :user_id, :source_media_bucket, :source_media_key, :detected_locale,
  :requested_locales, :status, :provider, :failure_reason, NOW(), NOW()
)
ON CONFLICT (video_id, source_media_bucket, source_media_key) DO UPDATE SET
  user_id = EXCLUDED.user_id,
  detected_locale = COALESCE(NULLIF(EXCLUDED.detected_locale, ''), subtitle_jobs.detected_locale),
  requested_locales = EXCLUDED.requested_locales,
  status = CASE
    WHEN subtitle_jobs.status = 'ready' THEN subtitle_jobs.status
    ELSE EXCLUDED.status
  END,
  provider = EXCLUDED.provider,
  failure_reason = CASE
    WHEN subtitle_jobs.status = 'ready' THEN subtitle_jobs.failure_reason
    ELSE EXCLUDED.failure_reason
  END,
  updated_at = NOW()
RETURNING ` + subtitleJobColumns
	rows, err := r.db.NamedQueryContext(ctx, query, job)
	if err != nil {
		return nil, fmt.Errorf("upsert subtitle job: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.StructScan(&out); err != nil {
			return nil, fmt.Errorf("scan subtitle job: %w", err)
		}
		return &out, nil
	}
	return nil, sql.ErrNoRows
}

func (r *SubtitleRepository) GetJob(ctx context.Context, id uuid.UUID) (*models.SubtitleJob, error) {
	var out models.SubtitleJob
	if err := r.db.GetContext(ctx, &out, `SELECT `+subtitleJobColumns+` FROM subtitle_jobs WHERE id = $1`, id); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *SubtitleRepository) MarkJobStatus(ctx context.Context, id uuid.UUID, status, detectedLocale string, failureReason *string) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE subtitle_jobs
SET status = $2,
    detected_locale = COALESCE(NULLIF($3, ''), detected_locale),
    failure_reason = $4,
    updated_at = NOW()
WHERE id = $1`, id, status, detectedLocale, failureReason)
	if err != nil {
		return fmt.Errorf("mark subtitle job status: %w", err)
	}
	return nil
}

func (r *SubtitleRepository) ReplaceSegments(ctx context.Context, jobID uuid.UUID, locale string, isSource bool, segments []models.SubtitleSegment) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin replace subtitle segments: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM subtitle_segments WHERE subtitle_job_id = $1 AND locale = $2`, jobID, locale); err != nil {
		return fmt.Errorf("delete existing subtitle segments: %w", err)
	}
	for i := range segments {
		seg := segments[i]
		seg.SubtitleJobID = jobID
		seg.Locale = locale
		seg.SegmentIndex = i
		seg.IsSource = isSource
		if _, err := tx.NamedExecContext(ctx, `
INSERT INTO subtitle_segments (
  subtitle_job_id, locale, segment_index, start_ms, end_ms, text, is_source, created_at, updated_at
) VALUES (
  :subtitle_job_id, :locale, :segment_index, :start_ms, :end_ms, :text, :is_source, NOW(), NOW()
)`, &seg); err != nil {
			return fmt.Errorf("insert subtitle segment: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit replace subtitle segments: %w", err)
	}
	return nil
}

func (r *SubtitleRepository) ListSegments(ctx context.Context, jobID uuid.UUID, locale string) ([]models.SubtitleSegment, error) {
	out := []models.SubtitleSegment{}
	if err := r.db.SelectContext(ctx, &out, `
SELECT id, subtitle_job_id, locale, segment_index, start_ms, end_ms, text, is_source, created_at, updated_at
FROM subtitle_segments
WHERE subtitle_job_id = $1 AND locale = $2
ORDER BY segment_index ASC`, jobID, locale); err != nil {
		return nil, fmt.Errorf("list subtitle segments: %w", err)
	}
	return out, nil
}

func (r *SubtitleRepository) UpsertTrack(ctx context.Context, track *models.SubtitleTrack) (*models.SubtitleTrack, error) {
	var out models.SubtitleTrack
	query := `
INSERT INTO subtitle_tracks (
  subtitle_job_id, video_id, locale, is_source, file_format, storage_bucket,
  storage_key, public_url, status, created_at, updated_at
) VALUES (
  :subtitle_job_id, :video_id, :locale, :is_source, :file_format, :storage_bucket,
  :storage_key, :public_url, :status, NOW(), NOW()
)
ON CONFLICT (video_id, locale, file_format) DO UPDATE SET
  subtitle_job_id = EXCLUDED.subtitle_job_id,
  is_source = EXCLUDED.is_source,
  storage_bucket = EXCLUDED.storage_bucket,
  storage_key = EXCLUDED.storage_key,
  public_url = EXCLUDED.public_url,
  status = EXCLUDED.status,
  updated_at = NOW()
RETURNING ` + subtitleTrackColumns
	rows, err := r.db.NamedQueryContext(ctx, query, track)
	if err != nil {
		return nil, fmt.Errorf("upsert subtitle track: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.StructScan(&out); err != nil {
			return nil, fmt.Errorf("scan subtitle track: %w", err)
		}
		return &out, nil
	}
	return nil, sql.ErrNoRows
}

func (r *SubtitleRepository) ListTracksByJob(ctx context.Context, jobID uuid.UUID) ([]*models.SubtitleTrack, error) {
	out := []*models.SubtitleTrack{}
	if err := r.db.SelectContext(ctx, &out, `SELECT `+subtitleTrackColumns+`
FROM subtitle_tracks
WHERE subtitle_job_id = $1
ORDER BY is_source DESC, locale ASC`, jobID); err != nil {
		return nil, fmt.Errorf("list subtitle tracks by job: %w", err)
	}
	return out, nil
}

func (r *SubtitleRepository) RequestedLocales(locales []string) pq.StringArray {
	if len(locales) == 0 {
		return pq.StringArray{}
	}
	return pq.StringArray(locales)
}
