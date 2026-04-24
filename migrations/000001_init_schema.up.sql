CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS text_resources (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  resource_type TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  field_name TEXT NOT NULL,
  owner_service TEXT NOT NULL,
  source_locale TEXT NOT NULL,
  source_text TEXT NOT NULL,
  source_text_hash TEXT NOT NULL,
  normalization_version INT NOT NULL DEFAULT 1,
  status TEXT NOT NULL DEFAULT 'pending',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT text_resources_identity_uniq UNIQUE (resource_type, resource_id, field_name)
);

CREATE INDEX IF NOT EXISTS idx_text_resources_hash ON text_resources(source_text_hash);
CREATE INDEX IF NOT EXISTS idx_text_resources_status ON text_resources(status, updated_at);

CREATE TABLE IF NOT EXISTS text_translations (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  text_resource_id UUID NOT NULL REFERENCES text_resources(id) ON DELETE CASCADE,
  target_locale TEXT NOT NULL,
  translated_text TEXT NOT NULL DEFAULT '',
  provider TEXT NOT NULL DEFAULT '',
  provider_model TEXT NOT NULL DEFAULT '',
  glossary_version TEXT NOT NULL DEFAULT '',
  translation_memory_version TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  failure_reason TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT text_translations_resource_locale_uniq UNIQUE (text_resource_id, target_locale)
);

CREATE INDEX IF NOT EXISTS idx_text_translations_locale_status ON text_translations(target_locale, status);
CREATE INDEX IF NOT EXISTS idx_text_translations_memory ON text_translations(target_locale, status, glossary_version);

CREATE TABLE IF NOT EXISTS translation_terms (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  term_type TEXT NOT NULL,
  source_value TEXT NOT NULL,
  protected_value TEXT NOT NULL,
  locale_scope TEXT NOT NULL DEFAULT '*',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT translation_terms_scope_value_uniq UNIQUE (locale_scope, source_value)
);

CREATE TABLE IF NOT EXISTS subtitle_jobs (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  video_id TEXT NOT NULL,
  user_id TEXT NOT NULL DEFAULT '',
  source_media_bucket TEXT NOT NULL,
  source_media_key TEXT NOT NULL,
  detected_locale TEXT NOT NULL DEFAULT '',
  requested_locales TEXT[] NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'pending',
  provider TEXT NOT NULL DEFAULT '',
  failure_reason TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT subtitle_jobs_video_source_uniq UNIQUE (video_id, source_media_bucket, source_media_key)
);

CREATE INDEX IF NOT EXISTS idx_subtitle_jobs_video ON subtitle_jobs(video_id);
CREATE INDEX IF NOT EXISTS idx_subtitle_jobs_status ON subtitle_jobs(status, updated_at);

CREATE TABLE IF NOT EXISTS subtitle_segments (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  subtitle_job_id UUID NOT NULL REFERENCES subtitle_jobs(id) ON DELETE CASCADE,
  locale TEXT NOT NULL,
  segment_index INT NOT NULL,
  start_ms INT NOT NULL,
  end_ms INT NOT NULL,
  text TEXT NOT NULL,
  is_source BOOL NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT subtitle_segments_job_locale_index_uniq UNIQUE (subtitle_job_id, locale, segment_index)
);

CREATE INDEX IF NOT EXISTS idx_subtitle_segments_job_locale ON subtitle_segments(subtitle_job_id, locale, segment_index);

CREATE TABLE IF NOT EXISTS subtitle_tracks (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  subtitle_job_id UUID NOT NULL REFERENCES subtitle_jobs(id) ON DELETE CASCADE,
  video_id TEXT NOT NULL,
  locale TEXT NOT NULL,
  is_source BOOL NOT NULL DEFAULT FALSE,
  file_format TEXT NOT NULL DEFAULT 'vtt',
  storage_bucket TEXT NOT NULL,
  storage_key TEXT NOT NULL,
  public_url TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'ready',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT subtitle_tracks_video_locale_format_uniq UNIQUE (video_id, locale, file_format)
);

CREATE INDEX IF NOT EXISTS idx_subtitle_tracks_video ON subtitle_tracks(video_id, locale);
CREATE INDEX IF NOT EXISTS idx_subtitle_tracks_job ON subtitle_tracks(subtitle_job_id);
