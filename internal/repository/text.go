package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type TextRepository struct {
	db *sqlx.DB
}

func NewTextRepository(db *sqlx.DB) *TextRepository {
	return &TextRepository{db: db}
}

const textResourceColumns = `
id, resource_type, resource_id, field_name, owner_service, source_locale, source_text,
source_text_hash, normalization_version, status, created_at, updated_at`

const textResourceColumnsQualified = `
tr.id, tr.resource_type, tr.resource_id, tr.field_name, tr.owner_service, tr.source_locale, tr.source_text,
tr.source_text_hash, tr.normalization_version, tr.status, tr.created_at, tr.updated_at`

const textTranslationColumns = `
id, text_resource_id, target_locale, translated_text, provider, provider_model,
glossary_version, translation_memory_version, status, failure_reason, created_at, updated_at`

func (r *TextRepository) UpsertResource(ctx context.Context, resource *models.TextResource) (*models.TextResource, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin upsert text resource: %w", err)
	}
	defer tx.Rollback()

	var existing struct {
		ID             uuid.UUID `db:"id"`
		SourceLocale   string    `db:"source_locale"`
		SourceTextHash string    `db:"source_text_hash"`
	}
	err = tx.GetContext(ctx, &existing, `
SELECT id, source_locale, source_text_hash
FROM text_resources
WHERE resource_type = $1 AND resource_id = $2 AND field_name = $3
FOR UPDATE`,
		resource.ResourceType, resource.ResourceID, resource.FieldName)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lock text resource: %w", err)
	}
	sourceChanged := err == nil && (existing.SourceTextHash != resource.SourceTextHash || existing.SourceLocale != resource.SourceLocale)

	var out models.TextResource
	query := `
INSERT INTO text_resources (
  resource_type, resource_id, field_name, owner_service, source_locale, source_text,
  source_text_hash, normalization_version, status, created_at, updated_at
) VALUES (
  :resource_type, :resource_id, :field_name, :owner_service, :source_locale, :source_text,
  :source_text_hash, :normalization_version, :status, NOW(), NOW()
)
ON CONFLICT (resource_type, resource_id, field_name) DO UPDATE SET
  owner_service = EXCLUDED.owner_service,
  source_locale = EXCLUDED.source_locale,
  source_text = EXCLUDED.source_text,
  source_text_hash = EXCLUDED.source_text_hash,
  normalization_version = EXCLUDED.normalization_version,
  status = EXCLUDED.status,
  updated_at = NOW()
RETURNING ` + textResourceColumns
	namedQuery, args, err := sqlx.Named(query, resource)
	if err != nil {
		return nil, fmt.Errorf("bind upsert text resource: %w", err)
	}
	namedQuery = tx.Rebind(namedQuery)
	rows, err := tx.QueryxContext(ctx, namedQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("upsert text resource: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.StructScan(&out); err != nil {
			return nil, fmt.Errorf("scan text resource: %w", err)
		}
		if sourceChanged {
			if _, err := tx.ExecContext(ctx, `DELETE FROM text_translations WHERE text_resource_id = $1`, out.ID); err != nil {
				return nil, fmt.Errorf("clear stale text translations: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit upsert text resource: %w", err)
		}
		return &out, nil
	}
	return nil, sql.ErrNoRows
}

func (r *TextRepository) MarkResourceStatus(ctx context.Context, id uuid.UUID, status string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE text_resources SET status = $2, updated_at = NOW() WHERE id = $1`, id, status)
	if err != nil {
		return fmt.Errorf("mark text resource status: %w", err)
	}
	return nil
}

func (r *TextRepository) DeleteResource(ctx context.Context, key models.TextResourceKey) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE text_resources
SET status = 'deleted', updated_at = NOW()
WHERE resource_type = $1 AND resource_id = $2 AND field_name = $3`,
		key.ResourceType, key.ResourceID, key.FieldName)
	if err != nil {
		return fmt.Errorf("delete text resource: %w", err)
	}
	return nil
}

func (r *TextRepository) GetResource(ctx context.Context, key models.TextResourceKey) (*models.TextResource, error) {
	var out models.TextResource
	if err := r.db.GetContext(ctx, &out, `SELECT `+textResourceColumns+`
FROM text_resources
WHERE resource_type = $1 AND resource_id = $2 AND field_name = $3 AND status <> 'deleted'`,
		key.ResourceType, key.ResourceID, key.FieldName); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TextRepository) GetResourceByID(ctx context.Context, id uuid.UUID) (*models.TextResource, error) {
	var out models.TextResource
	if err := r.db.GetContext(ctx, &out, `SELECT `+textResourceColumns+` FROM text_resources WHERE id = $1`, id); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TextRepository) GetResourcesByKeys(ctx context.Context, keys []models.TextResourceKey) (map[models.TextResourceKey]*models.TextResource, error) {
	out := make(map[models.TextResourceKey]*models.TextResource, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(keys)*3)
	query := `WITH input(resource_type, resource_id, field_name) AS (VALUES `
	for i, key := range keys {
		if i > 0 {
			query += ","
		}
		base := i*3 + 1
		query += fmt.Sprintf("($%d,$%d,$%d)", base, base+1, base+2)
		args = append(args, key.ResourceType, key.ResourceID, key.FieldName)
	}
	query += `)
SELECT ` + textResourceColumnsQualified + `
FROM text_resources tr
JOIN input i
  ON i.resource_type = tr.resource_type
 AND i.resource_id = tr.resource_id
 AND i.field_name = tr.field_name
WHERE tr.status <> 'deleted'`

	rows := []*models.TextResource{}
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("get text resources by keys: %w", err)
	}
	for _, row := range rows {
		if row == nil {
			continue
		}
		out[models.TextResourceKey{
			ResourceType: row.ResourceType,
			ResourceID:   row.ResourceID,
			FieldName:    row.FieldName,
		}] = row
	}
	return out, nil
}

func (r *TextRepository) GetTranslation(ctx context.Context, resourceID uuid.UUID, locale string) (*models.TextTranslation, error) {
	var out models.TextTranslation
	if err := r.db.GetContext(ctx, &out, `SELECT `+textTranslationColumns+`
FROM text_translations
WHERE text_resource_id = $1 AND target_locale = $2`, resourceID, locale); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TextRepository) GetTranslationsByResourceIDs(ctx context.Context, resourceIDs []uuid.UUID, locale string) (map[uuid.UUID]*models.TextTranslation, error) {
	out := make(map[uuid.UUID]*models.TextTranslation, len(resourceIDs))
	if len(resourceIDs) == 0 {
		return out, nil
	}
	query, args, err := sqlx.In(`SELECT `+textTranslationColumns+`
FROM text_translations
WHERE text_resource_id IN (?) AND target_locale = ?`, resourceIDs, locale)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)
	rows := []*models.TextTranslation{}
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.TextResourceID] = row
	}
	return out, nil
}

func (r *TextRepository) UpsertTranslation(ctx context.Context, translation *models.TextTranslation) (*models.TextTranslation, error) {
	var out models.TextTranslation
	query := `
INSERT INTO text_translations (
  text_resource_id, target_locale, translated_text, provider, provider_model,
  glossary_version, translation_memory_version, status, failure_reason, created_at, updated_at
) VALUES (
  :text_resource_id, :target_locale, :translated_text, :provider, :provider_model,
  :glossary_version, :translation_memory_version, :status, :failure_reason, NOW(), NOW()
)
ON CONFLICT (text_resource_id, target_locale) DO UPDATE SET
  translated_text = EXCLUDED.translated_text,
  provider = EXCLUDED.provider,
  provider_model = EXCLUDED.provider_model,
  glossary_version = EXCLUDED.glossary_version,
  translation_memory_version = EXCLUDED.translation_memory_version,
  status = EXCLUDED.status,
  failure_reason = EXCLUDED.failure_reason,
  updated_at = NOW()
RETURNING ` + textTranslationColumns
	rows, err := r.db.NamedQueryContext(ctx, query, translation)
	if err != nil {
		return nil, fmt.Errorf("upsert text translation: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.StructScan(&out); err != nil {
			return nil, fmt.Errorf("scan text translation: %w", err)
		}
		return &out, nil
	}
	return nil, sql.ErrNoRows
}

func (r *TextRepository) FindReusableTranslation(
	ctx context.Context,
	sourceTextHash string,
	sourceLocale string,
	targetLocale string,
	glossaryVersion string,
) (*models.TextTranslation, error) {
	var out models.TextTranslation
	err := r.db.GetContext(ctx, &out, `
SELECT
  tt.id, tt.text_resource_id, tt.target_locale, tt.translated_text, tt.provider, tt.provider_model,
  tt.glossary_version, tt.translation_memory_version, tt.status, tt.failure_reason, tt.created_at, tt.updated_at
FROM text_translations tt
JOIN text_resources tr ON tr.id = tt.text_resource_id
WHERE tr.source_text_hash = $1
  AND tr.source_locale = $2
  AND tt.target_locale = $3
  AND tt.glossary_version = $4
  AND tt.status = 'ready'
ORDER BY tt.updated_at DESC
LIMIT 1`, sourceTextHash, sourceLocale, targetLocale, glossaryVersion)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("find reusable translation: %w", err)
	}
	return &out, nil
}

func (r *TextRepository) ListTerms(ctx context.Context) ([]*models.TranslationTerm, error) {
	terms := []*models.TranslationTerm{}
	if err := r.db.SelectContext(ctx, &terms, `
SELECT id, term_type, source_value, protected_value, locale_scope, created_at, updated_at
FROM translation_terms
ORDER BY length(source_value) DESC`); err != nil {
		return nil, fmt.Errorf("list translation terms: %w", err)
	}
	return terms, nil
}
