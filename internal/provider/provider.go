package provider

import "context"

type TranslationRequest struct {
	SourceLocale string
	TargetLocale string
	Text         string
	GlossaryID   string
	MimeType     string
}

type TranslationBatchRequest struct {
	SourceLocale string
	TargetLocale string
	Texts        []string
	GlossaryID   string
	MimeType     string
}

type TranslationResult struct {
	Text          string
	Provider      string
	ProviderModel string
}

type TextTranslator interface {
	TranslateText(ctx context.Context, req TranslationRequest) (*TranslationResult, error)
}

type TextBatchTranslator interface {
	TranslateTextBatch(ctx context.Context, req TranslationBatchRequest) ([]*TranslationResult, error)
}

type LanguageDetector interface {
	DetectLanguage(ctx context.Context, text string) (string, error)
}

type TranscriptSegment struct {
	StartMS    int
	EndMS      int
	Text       string
	Confidence float32
}

type TranscriptRequest struct {
	GCSURI           string
	PreferredLocale  string
	CandidateLocales []string
}

type TranscriptResult struct {
	DetectedLocale string
	Segments       []TranscriptSegment
}

type TranscriptProvider interface {
	Transcribe(ctx context.Context, req TranscriptRequest) (*TranscriptResult, error)
}
