package service

import (
	"context"
	"strings"
	"testing"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/provider"
)

type recordingSubtitleTranslator struct {
	textRequests  []provider.TranslationRequest
	batchRequests []provider.TranslationBatchRequest
	textResponse  string
	batchResponse []*provider.TranslationResult
}

func (t *recordingSubtitleTranslator) TranslateText(ctx context.Context, req provider.TranslationRequest) (*provider.TranslationResult, error) {
	t.textRequests = append(t.textRequests, req)
	return &provider.TranslationResult{Text: t.textResponse, Provider: "test", ProviderModel: "test"}, nil
}

func (t *recordingSubtitleTranslator) TranslateTextBatch(ctx context.Context, req provider.TranslationBatchRequest) ([]*provider.TranslationResult, error) {
	t.batchRequests = append(t.batchRequests, req)
	return t.batchResponse, nil
}

func TestValidateSpeechAudioSource(t *testing.T) {
	t.Parallel()

	if err := validateSpeechAudioSource("videos/user-id/video-id/audio/speech.flac", "user-id", "video-id"); err != nil {
		t.Fatalf("expected speech audio source to be valid: %v", err)
	}
}

func TestValidateSpeechAudioSourceRejectsNonAudioSource(t *testing.T) {
	t.Parallel()

	invalid := []string{
		"videos/user-id/video-id/source.mp4",
		"videos/user-id/video-id/audio/preview.flac",
		"videos/user-id/audio/speech.flac",
		"videos/other-user/video-id/audio/speech.flac",
		"videos/user-id/other-video/audio/speech.flac",
		"audio/speech.flac",
		"",
	}
	for _, key := range invalid {
		if err := validateSpeechAudioSource(key, "user-id", "video-id"); err == nil {
			t.Fatalf("expected %q to be rejected", key)
		}
	}
}

func TestTranscriptRequestForSpeechDoesNotUseTranslationTargetsAsCandidates(t *testing.T) {
	t.Parallel()

	req := transcriptRequestForSpeech("gs://speech-staging/input.flac", "en-IN")

	if req.GCSURI != "gs://speech-staging/input.flac" {
		t.Fatalf("GCSURI = %q, want speech staging URI", req.GCSURI)
	}
	if req.PreferredLocale != "en-IN" {
		t.Fatalf("PreferredLocale = %q, want en-IN", req.PreferredLocale)
	}
	if len(req.CandidateLocales) != 0 {
		t.Fatalf("CandidateLocales = %#v, want empty so translation targets are not sent to Speech", req.CandidateLocales)
	}
}

func TestNormalizeTranscriptSegmentsSplitsLongCue(t *testing.T) {
	t.Parallel()

	segments := normalizeTranscriptSegments([]provider.TranscriptSegment{
		{
			StartMS: 0,
			EndMS:   30000,
			Text:    "My laptop is very slow. I need someone to fix it. Tell me how much cost it will come to me and how much time it will take to repair.",
		},
	})

	if len(segments) < 3 {
		t.Fatalf("len(segments) = %d, want multiple timed cues: %#v", len(segments), segments)
	}
	if segments[0].Text != "My laptop is very slow." {
		t.Fatalf("first cue text = %q", segments[0].Text)
	}
	for i, seg := range segments {
		if seg.EndMS <= seg.StartMS {
			t.Fatalf("segment %d has invalid time range: %#v", i, seg)
		}
		if i > 0 && seg.StartMS < segments[i-1].EndMS {
			t.Fatalf("segment %d overlaps previous segment: prev=%#v current=%#v", i, segments[i-1], seg)
		}
	}
}

func TestTranslateSegmentsUsesContextHTMLBlock(t *testing.T) {
	t.Parallel()

	translator := &recordingSubtitleTranslator{
		textResponse: `<div class="vihi-subtitle-translation"><p data-vihi-seg="0">નમસ્તે મિત્રો</p><p data-vihi-seg="1">અને અમે વિહી બનાવી રહ્યા છીએ</p></div>`,
	}
	service := &SubtitleService{translator: translator}
	source := []models.SubtitleSegment{
		{SegmentIndex: 0, StartMS: 0, EndMS: 1200, Text: "Hello friends"},
		{SegmentIndex: 1, StartMS: 1200, EndMS: 2600, Text: "and we are building Vihi"},
	}

	got, err := service.translateSegments(context.Background(), source, "en-IN", "gu-IN")
	if err != nil {
		t.Fatalf("translateSegments returned error: %v", err)
	}
	if len(translator.textRequests) != 1 {
		t.Fatalf("text request count = %d, want 1", len(translator.textRequests))
	}
	req := translator.textRequests[0]
	if req.MimeType != "text/html" {
		t.Fatalf("MimeType = %q, want text/html", req.MimeType)
	}
	if !strings.Contains(req.Text, `data-vihi-seg="0"`) || !strings.Contains(req.Text, `data-vihi-seg="1"`) {
		t.Fatalf("request text did not include stable segment markers: %s", req.Text)
	}
	if len(translator.batchRequests) != 0 {
		t.Fatalf("batch request count = %d, want 0", len(translator.batchRequests))
	}
	if got[0].Text != "નમસ્તે મિત્રો" {
		t.Fatalf("first translated text = %q", got[0].Text)
	}
	if got[1].Text != "અને અમે વિહી બનાવી રહ્યા છીએ" {
		t.Fatalf("second translated text = %q", got[1].Text)
	}
	if got[1].StartMS != source[1].StartMS || got[1].EndMS != source[1].EndMS {
		t.Fatalf("timing was not preserved: got=%#v source=%#v", got[1], source[1])
	}
}

func TestTranslateSegmentsFallsBackWhenContextBlockCannotBeParsed(t *testing.T) {
	t.Parallel()

	translator := &recordingSubtitleTranslator{
		textResponse: "નમસ્તે મિત્રો",
		batchResponse: []*provider.TranslationResult{
			{Text: "નમસ્તે મિત્રો", Provider: "test", ProviderModel: "test"},
			{Text: "અને અમે વિહી બનાવી રહ્યા છીએ", Provider: "test", ProviderModel: "test"},
		},
	}
	service := &SubtitleService{translator: translator}
	source := []models.SubtitleSegment{
		{SegmentIndex: 0, StartMS: 0, EndMS: 1200, Text: "Hello friends"},
		{SegmentIndex: 1, StartMS: 1200, EndMS: 2600, Text: "and we are building Vihi"},
	}

	got, err := service.translateSegments(context.Background(), source, "en-IN", "gu-IN")
	if err != nil {
		t.Fatalf("translateSegments returned error: %v", err)
	}
	if len(translator.textRequests) != 1 {
		t.Fatalf("text request count = %d, want 1", len(translator.textRequests))
	}
	if len(translator.batchRequests) != 1 {
		t.Fatalf("batch request count = %d, want 1", len(translator.batchRequests))
	}
	if got[0].Text != "નમસ્તે મિત્રો" || got[1].Text != "અને અમે વિહી બનાવી રહ્યા છીએ" {
		t.Fatalf("unexpected fallback translations: %#v", got)
	}
}
