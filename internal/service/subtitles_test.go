package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/provider"
	"github.com/google/uuid"
	"github.com/lib/pq"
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

type fakeSubtitleRepository struct {
	statuses      []string
	failureReason *string
	replaced      []string
	tracks        []models.SubtitleTrack
	presetTracks  []*models.SubtitleTrack
}

func (r *fakeSubtitleRepository) UpsertJob(ctx context.Context, job *models.SubtitleJob) (*models.SubtitleJob, error) {
	return job, nil
}

func (r *fakeSubtitleRepository) GetJob(ctx context.Context, id uuid.UUID) (*models.SubtitleJob, error) {
	return nil, errors.New("not implemented")
}

func (r *fakeSubtitleRepository) MarkJobStatus(ctx context.Context, id uuid.UUID, status, detectedLocale string, failureReason *string) error {
	r.statuses = append(r.statuses, status)
	r.failureReason = failureReason
	return nil
}

func (r *fakeSubtitleRepository) ReplaceSegments(ctx context.Context, jobID uuid.UUID, locale string, isSource bool, segments []models.SubtitleSegment) error {
	r.replaced = append(r.replaced, locale)
	return nil
}

func (r *fakeSubtitleRepository) UpsertTrack(ctx context.Context, track *models.SubtitleTrack) (*models.SubtitleTrack, error) {
	out := *track
	out.ID = uuid.New()
	r.tracks = append(r.tracks, out)
	return &out, nil
}

func (r *fakeSubtitleRepository) ListTracksByJob(ctx context.Context, jobID uuid.UUID) ([]*models.SubtitleTrack, error) {
	return r.presetTracks, nil
}

type fakeSubtitleStorage struct {
	uploaded []string
}

func (s *fakeSubtitleStorage) StageS3ObjectToGCS(ctx context.Context, sourceBucket, sourceKey, destKey string) (string, error) {
	return "gs://speech-staging/" + destKey, nil
}

func (s *fakeSubtitleStorage) UploadCaption(ctx context.Context, userID, videoID, locale string, body []byte) (bucket, key, publicURL string, err error) {
	s.uploaded = append(s.uploaded, locale)
	key = "videos/" + userID + "/" + videoID + "/captions/" + locale + ".vtt"
	return "media", key, "https://media.example.test/" + key, nil
}

type fakeTranscriptProvider struct{}

func (p fakeTranscriptProvider) Transcribe(ctx context.Context, req provider.TranscriptRequest) (*provider.TranscriptResult, error) {
	return &provider.TranscriptResult{
		DetectedLocale: "en-IN",
		Segments: []provider.TranscriptSegment{
			{StartMS: 0, EndMS: 1600, Text: "Hello friends"},
		},
	}, nil
}

type failingLocaleRegistrar struct {
	failLocale string
	attempts   []string
}

func (r *failingLocaleRegistrar) RegisterCaptionTrack(ctx context.Context, track models.SubtitleTrack) error {
	r.attempts = append(r.attempts, track.Locale)
	if track.Locale == r.failLocale {
		return errors.New("video-service rejected locale")
	}
	return nil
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

func TestProcessJobContinuesAfterTargetLocaleRegistrationFailure(t *testing.T) {
	t.Parallel()

	locales := []string{"en-IN", "hi-IN", "ta-IN", "te-IN", "bn-IN", "or-IN", "mr-IN", "gu-IN", "kn-IN", "ml-IN"}
	repo := &fakeSubtitleRepository{}
	registrar := &failingLocaleRegistrar{failLocale: "or-IN"}
	service := &SubtitleService{
		cfg: config.LocalizationConfig{
			DefaultLocale:    "en-IN",
			SupportedLocales: locales,
		},
		repo: repo,
		translator: &recordingSubtitleTranslator{
			textResponse: `<div class="vihi-subtitle-translation"><p data-vihi-seg="0">Translated caption</p></div>`,
		},
		transcriber: fakeTranscriptProvider{},
		storage:     &fakeSubtitleStorage{},
		registrar:   registrar,
	}
	job := &models.SubtitleJob{
		ID:                uuid.New(),
		VideoID:           "video-id",
		UserID:            "user-id",
		SourceMediaBucket: "media",
		SourceMediaKey:    "videos/user-id/video-id/audio/speech.flac",
		RequestedLocales:  pq.StringArray(locales),
		Status:            models.StatusPending,
	}

	err := service.ProcessJob(context.Background(), job)
	if err == nil {
		t.Fatal("ProcessJob returned nil, want failed job after target locale registration failure")
	}
	if !strings.Contains(err.Error(), "or-IN") || !strings.Contains(err.Error(), "video-service rejected locale") {
		t.Fatalf("ProcessJob error = %q, want target locale and root cause", err.Error())
	}
	wantAttempts := []string{"en-IN", "hi-IN", "ta-IN", "te-IN", "bn-IN", "or-IN", "mr-IN", "gu-IN", "kn-IN", "ml-IN"}
	if !reflect.DeepEqual(registrar.attempts, wantAttempts) {
		t.Fatalf("register attempts = %#v, want %#v", registrar.attempts, wantAttempts)
	}
	if len(repo.statuses) != 2 || repo.statuses[0] != models.StatusProcessing || repo.statuses[1] != models.StatusFailed {
		t.Fatalf("statuses = %#v, want processing then failed", repo.statuses)
	}
	if repo.failureReason == nil || !strings.Contains(*repo.failureReason, "or-IN") {
		t.Fatalf("failure reason = %#v, want failed locale", repo.failureReason)
	}
	if !reflect.DeepEqual(repo.replaced, wantAttempts) {
		t.Fatalf("replaced locales = %#v, want all locales despite one registration failure", repo.replaced)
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

type stubTranscriptProvider struct {
	result *provider.TranscriptResult
}

func (p stubTranscriptProvider) Transcribe(ctx context.Context, req provider.TranscriptRequest) (*provider.TranscriptResult, error) {
	return p.result, nil
}

func TestFilterTranscriptSegmentsRejectsNonSpeechContent(t *testing.T) {
	t.Parallel()

	service := &SubtitleService{cfg: config.LocalizationConfig{}}
	got := service.filterTranscriptSegments([]provider.TranscriptSegment{
		{StartMS: 0, EndMS: 2000, Text: "3 1 2 3 0 0 0 0 0 0", Confidence: 0.95},
		{StartMS: 2000, EndMS: 3000, Text: "Call 911 now", Confidence: 0.4},
		{StartMS: 3000, EndMS: 4000, Text: "100", Confidence: 0.9},
	})

	if len(got) != 1 {
		t.Fatalf("len(kept) = %d, want 1: %#v", len(got), got)
	}
	if got[0].Text != "Call 911 now" {
		t.Fatalf("kept segment = %q, want the cue containing letters", got[0].Text)
	}
}

func TestFilterTranscriptSegmentsAppliesConfidenceThreshold(t *testing.T) {
	t.Parallel()

	service := &SubtitleService{cfg: config.LocalizationConfig{SpeechMinConfidence: 0.5}}
	got := service.filterTranscriptSegments([]provider.TranscriptSegment{
		{StartMS: 0, EndMS: 1000, Text: "clear speech here", Confidence: 0.8},
		{StartMS: 1000, EndMS: 2000, Text: "mumbled noise", Confidence: 0.2},
	})

	if len(got) != 1 {
		t.Fatalf("len(kept) = %d, want 1: %#v", len(got), got)
	}
	if got[0].Text != "clear speech here" {
		t.Fatalf("kept segment = %q, want the high-confidence cue", got[0].Text)
	}
}

func TestProcessJobCompletesReadyWithNoTrackWhenNoSpeechDetected(t *testing.T) {
	t.Parallel()

	repo := &fakeSubtitleRepository{}
	storage := &fakeSubtitleStorage{}
	registrar := &failingLocaleRegistrar{}
	service := &SubtitleService{
		cfg: config.LocalizationConfig{
			DefaultLocale:    "en-IN",
			SupportedLocales: []string{"en-IN", "hi-IN"},
		},
		repo:        repo,
		translator:  &recordingSubtitleTranslator{},
		transcriber: stubTranscriptProvider{result: &provider.TranscriptResult{
			DetectedLocale: "en-IN",
			Segments: []provider.TranscriptSegment{
				{StartMS: 0, EndMS: 2000, Text: "3123000000", Confidence: 0.97},
			},
		}},
		storage:   storage,
		registrar: registrar,
	}
	job := &models.SubtitleJob{
		ID:                uuid.New(),
		VideoID:           "video-id",
		UserID:            "user-id",
		SourceMediaBucket: "media",
		SourceMediaKey:    "videos/user-id/video-id/audio/speech.flac",
		RequestedLocales:  pq.StringArray([]string{"en-IN", "hi-IN"}),
		Status:            models.StatusPending,
	}

	if err := service.ProcessJob(context.Background(), job); err != nil {
		t.Fatalf("ProcessJob returned error, want clean no-speech completion: %v", err)
	}
	if len(repo.statuses) != 2 || repo.statuses[0] != models.StatusProcessing || repo.statuses[1] != models.StatusReady {
		t.Fatalf("statuses = %#v, want processing then ready", repo.statuses)
	}
	if repo.failureReason != nil {
		t.Fatalf("failureReason = %#v, want nil for no-speech outcome", repo.failureReason)
	}
	if len(repo.tracks) != 0 || len(storage.uploaded) != 0 {
		t.Fatalf("expected no caption tracks; tracks=%#v uploaded=%#v", repo.tracks, storage.uploaded)
	}
	if len(repo.replaced) != 0 {
		t.Fatalf("expected no segments replaced; replaced=%#v", repo.replaced)
	}
	if len(registrar.attempts) != 0 {
		t.Fatalf("expected no caption registration attempts; attempts=%#v", registrar.attempts)
	}
}

type recordingRegistrar struct {
	registrations []models.SubtitleTrack
}

func (r *recordingRegistrar) RegisterCaptionTrack(ctx context.Context, track models.SubtitleTrack) error {
	r.registrations = append(r.registrations, track)
	return nil
}

func TestProcessJobClearsExistingTracksWhenNoSpeechDetected(t *testing.T) {
	t.Parallel()

	repo := &fakeSubtitleRepository{
		presetTracks: []*models.SubtitleTrack{
			{VideoID: "video-id", Locale: "en-IN", IsSource: true, FileFormat: "vtt", Status: models.StatusReady},
			{VideoID: "video-id", Locale: "hi-IN", FileFormat: "vtt", Status: models.StatusReady},
		},
	}
	registrar := &recordingRegistrar{}
	storage := &fakeSubtitleStorage{}
	service := &SubtitleService{
		cfg:         config.LocalizationConfig{DefaultLocale: "en-IN", SupportedLocales: []string{"en-IN", "hi-IN"}},
		repo:        repo,
		translator:  &recordingSubtitleTranslator{},
		transcriber: stubTranscriptProvider{result: &provider.TranscriptResult{
			DetectedLocale: "en-IN",
			Segments:       []provider.TranscriptSegment{{StartMS: 0, EndMS: 2000, Text: "3123000000", Confidence: 0.97}},
		}},
		storage:   storage,
		registrar: registrar,
	}
	job := &models.SubtitleJob{
		ID:                uuid.New(),
		VideoID:           "video-id",
		UserID:            "user-id",
		SourceMediaBucket: "media",
		SourceMediaKey:    "videos/user-id/video-id/audio/speech.flac",
		RequestedLocales:  pq.StringArray([]string{"en-IN", "hi-IN"}),
		Status:            models.StatusPending,
	}

	if err := service.ProcessJob(context.Background(), job); err != nil {
		t.Fatalf("ProcessJob returned error: %v", err)
	}
	// Each pre-existing track must be re-registered with a non-served status so
	// video-service stops serving the stale (hallucinated) caption.
	if len(registrar.registrations) != 2 {
		t.Fatalf("registrations = %d, want 2 (en-IN, hi-IN)", len(registrar.registrations))
	}
	for _, reg := range registrar.registrations {
		if reg.Status != models.StatusDeleted {
			t.Fatalf("track %s re-registered with status %q, want %q", reg.Locale, reg.Status, models.StatusDeleted)
		}
	}
	// Local segments cleared for both locales, no new caption track uploaded, job ready.
	if !reflect.DeepEqual(repo.replaced, []string{"en-IN", "hi-IN"}) {
		t.Fatalf("replaced (cleared) locales = %#v, want en-IN, hi-IN", repo.replaced)
	}
	if len(storage.uploaded) != 0 {
		t.Fatalf("expected no caption uploads, got %#v", storage.uploaded)
	}
	if repo.statuses[len(repo.statuses)-1] != models.StatusReady || repo.failureReason != nil {
		t.Fatalf("job should end ready with no failure; statuses=%#v reason=%#v", repo.statuses, repo.failureReason)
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
