package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
	StatusDeleted    = "deleted"
)

const (
	ProviderGoogleTranslate = "google_translate_advanced"
	ProviderGoogleSpeech    = "google_speech_to_text_v2"
)

type TextResourceKey struct {
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	FieldName    string `json:"field_name"`
}

type TextResource struct {
	ID                   uuid.UUID `db:"id"`
	ResourceType         string    `db:"resource_type"`
	ResourceID           string    `db:"resource_id"`
	FieldName            string    `db:"field_name"`
	OwnerService         string    `db:"owner_service"`
	SourceLocale         string    `db:"source_locale"`
	SourceText           string    `db:"source_text"`
	SourceTextHash       string    `db:"source_text_hash"`
	NormalizationVersion int       `db:"normalization_version"`
	Status               string    `db:"status"`
	CreatedAt            time.Time `db:"created_at"`
	UpdatedAt            time.Time `db:"updated_at"`
}

type TextTranslation struct {
	ID                       uuid.UUID `db:"id"`
	TextResourceID           uuid.UUID `db:"text_resource_id"`
	TargetLocale             string    `db:"target_locale"`
	TranslatedText           string    `db:"translated_text"`
	Provider                 string    `db:"provider"`
	ProviderModel            string    `db:"provider_model"`
	GlossaryVersion          string    `db:"glossary_version"`
	TranslationMemoryVersion string    `db:"translation_memory_version"`
	Status                   string    `db:"status"`
	FailureReason            *string   `db:"failure_reason"`
	CreatedAt                time.Time `db:"created_at"`
	UpdatedAt                time.Time `db:"updated_at"`
}

type TranslationTerm struct {
	ID             uuid.UUID `db:"id"`
	TermType       string    `db:"term_type"`
	SourceValue    string    `db:"source_value"`
	ProtectedValue string    `db:"protected_value"`
	LocaleScope    string    `db:"locale_scope"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

type SubtitleJob struct {
	ID                uuid.UUID      `db:"id"`
	VideoID           string         `db:"video_id"`
	UserID            string         `db:"user_id"`
	SourceMediaBucket string         `db:"source_media_bucket"`
	SourceMediaKey    string         `db:"source_media_key"`
	DetectedLocale    string         `db:"detected_locale"`
	RequestedLocales  pq.StringArray `db:"requested_locales"`
	Status            string         `db:"status"`
	Provider          string         `db:"provider"`
	FailureReason     *string        `db:"failure_reason"`
	CreatedAt         time.Time      `db:"created_at"`
	UpdatedAt         time.Time      `db:"updated_at"`
}

type SubtitleSegment struct {
	ID            uuid.UUID `db:"id"`
	SubtitleJobID uuid.UUID `db:"subtitle_job_id"`
	Locale        string    `db:"locale"`
	SegmentIndex  int       `db:"segment_index"`
	StartMS       int       `db:"start_ms"`
	EndMS         int       `db:"end_ms"`
	Text          string    `db:"text"`
	IsSource      bool      `db:"is_source"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

type SubtitleTrack struct {
	ID            uuid.UUID `db:"id"`
	SubtitleJobID uuid.UUID `db:"subtitle_job_id"`
	VideoID       string    `db:"video_id"`
	Locale        string    `db:"locale"`
	IsSource      bool      `db:"is_source"`
	FileFormat    string    `db:"file_format"`
	StorageBucket string    `db:"storage_bucket"`
	StorageKey    string    `db:"storage_key"`
	PublicURL     string    `db:"public_url"`
	Status        string    `db:"status"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

type CloudEventEnvelope struct {
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Source      string          `json:"source"`
	ID          string          `json:"id"`
	Time        time.Time       `json:"time"`
	Data        json.RawMessage `json:"data"`
}

type TextUpsertEvent struct {
	TextResourceKey
	OwnerService string `json:"owner_service"`
	SourceLocale string `json:"source_locale"`
	SourceText   string `json:"source_text"`
	VersionHash  string `json:"version_hash,omitempty"`
}

type TextDeleteEvent struct {
	TextResourceKey
}

type SubtitleRequestEvent struct {
	VideoID          string   `json:"video_id"`
	UserID           string   `json:"user_id"`
	SourceBucket     string   `json:"source_bucket"`
	SourceKey        string   `json:"source_key"`
	SourceLocale     string   `json:"source_locale,omitempty"`
	RequestedLocales []string `json:"requested_locales"`
	Force            bool     `json:"force,omitempty"`
}
