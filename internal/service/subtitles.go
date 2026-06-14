package service

import (
	"context"
	"fmt"
	"html"
	"log"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/provider"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/repository"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/storage"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/vtt"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const subtitleTranslationBlockSize = 24

var (
	subtitleTranslationSegmentPattern = regexp.MustCompile(`(?is)<p\b[^>]*\bdata-vihi-seg\s*=\s*["']?(\d+)["']?[^>]*>(.*?)</p>`)
	htmlTagPattern                    = regexp.MustCompile(`(?is)<[^>]+>`)
)

type CaptionRegistrar interface {
	RegisterCaptionTrack(ctx context.Context, track models.SubtitleTrack) error
}

type subtitleRepository interface {
	UpsertJob(ctx context.Context, job *models.SubtitleJob) (*models.SubtitleJob, error)
	GetJob(ctx context.Context, id uuid.UUID) (*models.SubtitleJob, error)
	MarkJobStatus(ctx context.Context, id uuid.UUID, status, detectedLocale string, failureReason *string) error
	ReplaceSegments(ctx context.Context, jobID uuid.UUID, locale string, isSource bool, segments []models.SubtitleSegment) error
	UpsertTrack(ctx context.Context, track *models.SubtitleTrack) (*models.SubtitleTrack, error)
	ListTracksByJob(ctx context.Context, jobID uuid.UUID) ([]*models.SubtitleTrack, error)
}

type subtitleStorage interface {
	StageS3ObjectToGCS(ctx context.Context, sourceBucket, sourceKey, destKey string) (string, error)
	UploadCaption(ctx context.Context, userID, videoID, locale string, body []byte) (bucket, key, publicURL string, err error)
}

type SubtitleService struct {
	cfg         config.LocalizationConfig
	repo        subtitleRepository
	translator  provider.TextTranslator
	transcriber provider.TranscriptProvider
	storage     subtitleStorage
	registrar   CaptionRegistrar
}

func NewSubtitleService(
	cfg config.LocalizationConfig,
	repo *repository.SubtitleRepository,
	translator provider.TextTranslator,
	transcriber provider.TranscriptProvider,
	storage *storage.MediaStorage,
	registrar CaptionRegistrar,
) *SubtitleService {
	return &SubtitleService{
		cfg:         cfg,
		repo:        repo,
		translator:  translator,
		transcriber: transcriber,
		storage:     storage,
		registrar:   registrar,
	}
}

func (s *SubtitleService) RequestJob(ctx context.Context, event models.SubtitleRequestEvent) (*models.SubtitleJob, error) {
	locales := normalizeRequestedLocales(event.RequestedLocales, s.cfg.SupportedLocales)
	job, err := s.repo.UpsertJob(ctx, &models.SubtitleJob{
		VideoID:           strings.TrimSpace(event.VideoID),
		UserID:            strings.TrimSpace(event.UserID),
		SourceMediaBucket: strings.TrimSpace(event.SourceBucket),
		SourceMediaKey:    strings.TrimSpace(event.SourceKey),
		DetectedLocale:    NormalizeLocale(event.SourceLocale, ""),
		RequestedLocales:  pq.StringArray(locales),
		Status:            models.StatusPending,
		Provider:          models.ProviderGoogleSpeech,
	})
	if err != nil {
		return nil, err
	}
	if event.Force && job.Status == models.StatusReady {
		if err := s.repo.MarkJobStatus(ctx, job.ID, models.StatusPending, job.DetectedLocale, nil); err != nil {
			return nil, err
		}
		job.Status = models.StatusPending
		job.FailureReason = nil
	}
	return job, nil
}

func (s *SubtitleService) ProcessJob(ctx context.Context, job *models.SubtitleJob) error {
	if s.transcriber == nil || s.storage == nil {
		return fmt.Errorf("subtitle provider and storage must be configured")
	}
	if job.Status == models.StatusReady {
		return nil
	}
	if err := s.repo.MarkJobStatus(ctx, job.ID, models.StatusProcessing, "", nil); err != nil {
		return err
	}
	runCtx := ctx
	cancel := func() {}
	if s.cfg.SubtitleJobTimeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, s.cfg.SubtitleJobTimeout)
	}
	defer cancel()

	preferredLocale := NormalizeLocale(job.DetectedLocale, s.cfg.DefaultLocale)
	if err := validateSpeechAudioSource(job.SourceMediaKey, job.UserID, job.VideoID); err != nil {
		return s.failJob(ctx, job.ID, err)
	}
	gcsKey := filepath.ToSlash(filepath.Join("speech-input", job.VideoID, filepath.Base(job.SourceMediaKey)))
	gcsURI, err := s.storage.StageS3ObjectToGCS(runCtx, job.SourceMediaBucket, job.SourceMediaKey, gcsKey)
	if err != nil {
		return s.failJob(ctx, job.ID, err)
	}
	transcript, err := s.transcriber.Transcribe(runCtx, transcriptRequestForSpeech(gcsURI, preferredLocale))
	if err != nil {
		return s.failJob(ctx, job.ID, err)
	}
	sourceLocale := NormalizeLocale(transcript.DetectedLocale, s.cfg.DefaultLocale)
	keptSegments := s.filterTranscriptSegments(transcript.Segments)
	normalizedTranscriptSegments := normalizeTranscriptSegments(keptSegments)
	sourceSegments := make([]models.SubtitleSegment, 0, len(normalizedTranscriptSegments))
	for i, seg := range normalizedTranscriptSegments {
		sourceSegments = append(sourceSegments, models.SubtitleSegment{
			SegmentIndex: i,
			StartMS:      seg.StartMS,
			EndMS:        seg.EndMS,
			Text:         NormalizeText(seg.Text),
			IsSource:     true,
		})
	}
	if len(sourceSegments) == 0 {
		// No usable speech detected (silent/music/ambient video or all segments
		// rejected as hallucinations). Remove any caption tracks a previous run may
		// have produced (e.g. earlier hallucinated captions), then complete the job
		// cleanly with no caption track so the player simply shows no CC.
		if err := s.removeExistingCaptionTracks(runCtx, job); err != nil {
			return s.failJob(ctx, job.ID, fmt.Errorf("clear stale caption tracks: %w", err))
		}
		log.Printf("[subtitle] job=%s video=%s no usable speech detected; cleared any existing caption tracks", job.ID, job.VideoID)
		return s.repo.MarkJobStatus(ctx, job.ID, models.StatusReady, sourceLocale, nil)
	}
	if err := s.repo.ReplaceSegments(runCtx, job.ID, sourceLocale, true, sourceSegments); err != nil {
		return s.failJob(ctx, job.ID, err)
	}
	if err := s.compileAndRegister(runCtx, job, sourceLocale, true, sourceSegments); err != nil {
		return s.failJob(ctx, job.ID, err)
	}
	targetFailures := make([]subtitleLocaleFailure, 0)
	for _, locale := range normalizeRequestedLocales(job.RequestedLocales, s.cfg.SupportedLocales) {
		if locale == sourceLocale {
			continue
		}
		if err := s.processSubtitleTargetLocale(runCtx, job, sourceSegments, sourceLocale, locale); err != nil {
			targetFailures = append(targetFailures, subtitleLocaleFailure{Locale: locale, Err: err})
			if runCtx.Err() != nil {
				return s.failJob(ctx, job.ID, subtitleLocaleFailuresError(targetFailures))
			}
			continue
		}
	}
	if len(targetFailures) > 0 {
		return s.failJob(ctx, job.ID, subtitleLocaleFailuresError(targetFailures))
	}
	return s.repo.MarkJobStatus(ctx, job.ID, models.StatusReady, sourceLocale, nil)
}

func (s *SubtitleService) processSubtitleTargetLocale(
	ctx context.Context,
	job *models.SubtitleJob,
	sourceSegments []models.SubtitleSegment,
	sourceLocale string,
	targetLocale string,
) error {
	translated, err := s.translateSegments(ctx, sourceSegments, sourceLocale, targetLocale)
	if err != nil {
		return fmt.Errorf("translate segments: %w", err)
	}
	if err := s.repo.ReplaceSegments(ctx, job.ID, targetLocale, false, translated); err != nil {
		return fmt.Errorf("replace translated segments: %w", err)
	}
	if err := s.compileAndRegister(ctx, job, targetLocale, false, translated); err != nil {
		return fmt.Errorf("compile/register caption track: %w", err)
	}
	return nil
}

type subtitleLocaleFailure struct {
	Locale string
	Err    error
}

func subtitleLocaleFailuresError(failures []subtitleLocaleFailure) error {
	var b strings.Builder
	b.WriteString("subtitle target locale failures")
	for i, failure := range failures {
		if i == 0 {
			b.WriteString(": ")
		} else {
			b.WriteString("; ")
		}
		b.WriteString(failure.Locale)
		b.WriteString(": ")
		if failure.Err != nil {
			b.WriteString(failure.Err.Error())
		} else {
			b.WriteString("unknown error")
		}
	}
	return fmt.Errorf("%s", b.String())
}

func transcriptRequestForSpeech(gcsURI, preferredLocale string) provider.TranscriptRequest {
	return provider.TranscriptRequest{
		GCSURI:          gcsURI,
		PreferredLocale: preferredLocale,
	}
}

// filterTranscriptSegments drops ASR hallucinations before they become captions.
// Two independent gates:
//   - content heuristic (always on): rejects cues with no letter content, which is
//     the shape of non-speech hallucinations (e.g. "3123000000"). This is the
//     effective guard — measured Chirp 2 confidence does not separate
//     hallucinations from real speech (a "0 1 2 3..." cue scored higher than real
//     speech), so the confidence gate below stays disabled by default.
//   - confidence threshold (SPEECH_MIN_CONFIDENCE, default 0.0 = disabled): drops
//     cues below the configured confidence; left as an operator knob only.
func (s *SubtitleService) filterTranscriptSegments(segments []provider.TranscriptSegment) []provider.TranscriptSegment {
	minConfidence := float32(s.cfg.SpeechMinConfidence)
	out := make([]provider.TranscriptSegment, 0, len(segments))
	for _, seg := range segments {
		if !hasSpeechContent(NormalizeText(seg.Text)) {
			continue
		}
		if minConfidence > 0 && seg.Confidence < minConfidence {
			continue
		}
		out = append(out, seg)
	}
	return out
}

func normalizeTranscriptSegments(segments []provider.TranscriptSegment) []provider.TranscriptSegment {
	out := make([]provider.TranscriptSegment, 0, len(segments))
	for _, seg := range segments {
		out = append(out, splitLongTranscriptSegment(seg)...)
	}
	for i := 1; i < len(out); i++ {
		if out[i].StartMS < out[i-1].EndMS {
			out[i].StartMS = out[i-1].EndMS
		}
		if out[i].EndMS <= out[i].StartMS {
			out[i].EndMS = out[i].StartMS + 1200
		}
	}
	return out
}

func splitLongTranscriptSegment(seg provider.TranscriptSegment) []provider.TranscriptSegment {
	const (
		maxCueDurationMS = 4500
		maxCueChars      = 64
	)
	text := NormalizeText(seg.Text)
	duration := seg.EndMS - seg.StartMS
	if text == "" || duration <= 0 {
		return nil
	}
	if duration <= maxCueDurationMS && len([]rune(text)) <= maxCueChars {
		seg.Text = text
		return []provider.TranscriptSegment{seg}
	}
	chunks := splitCaptionText(text, maxCueChars)
	if len(chunks) <= 1 {
		seg.Text = text
		return []provider.TranscriptSegment{seg}
	}
	totalWeight := 0
	weights := make([]int, len(chunks))
	for i, chunk := range chunks {
		weights[i] = len([]rune(chunk))
		if weights[i] == 0 {
			weights[i] = 1
		}
		totalWeight += weights[i]
	}
	out := make([]provider.TranscriptSegment, 0, len(chunks))
	cursor := seg.StartMS
	for i, chunk := range chunks {
		end := seg.EndMS
		if i < len(chunks)-1 {
			end = cursor + duration*weights[i]/totalWeight
		}
		if end <= cursor {
			end = cursor + 1200
		}
		out = append(out, provider.TranscriptSegment{StartMS: cursor, EndMS: end, Text: chunk})
		cursor = end
	}
	return out
}

func splitCaptionText(text string, maxChars int) []string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	chunks := make([]string, 0, len(words)/8+1)
	current := ""
	for _, word := range words {
		next := word
		if current != "" {
			next = current + " " + word
		}
		if current != "" && (len([]rune(next)) > maxChars || strings.HasSuffix(current, ".") || strings.HasSuffix(current, "?") || strings.HasSuffix(current, "!")) {
			chunks = append(chunks, current)
			current = word
			continue
		}
		current = next
	}
	if current != "" {
		chunks = append(chunks, current)
	}
	return chunks
}

func (s *SubtitleService) GetJob(ctx context.Context, id uuid.UUID) (*models.SubtitleJob, []*models.SubtitleTrack, error) {
	job, err := s.repo.GetJob(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	tracks, err := s.repo.ListTracksByJob(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return job, tracks, nil
}

func (s *SubtitleService) translateSegments(ctx context.Context, source []models.SubtitleSegment, sourceLocale, targetLocale string) ([]models.SubtitleSegment, error) {
	if s.translator == nil {
		return nil, fmt.Errorf("text translator must be configured")
	}
	if translated, err := s.translateSegmentsWithContext(ctx, source, sourceLocale, targetLocale); err == nil {
		return translated, nil
	}
	return s.translateSegmentsIndividually(ctx, source, sourceLocale, targetLocale)
}

func (s *SubtitleService) translateSegmentsWithContext(ctx context.Context, source []models.SubtitleSegment, sourceLocale, targetLocale string) ([]models.SubtitleSegment, error) {
	out := make([]models.SubtitleSegment, 0, len(source))
	for start := 0; start < len(source); start += subtitleTranslationBlockSize {
		end := start + subtitleTranslationBlockSize
		if end > len(source) {
			end = len(source)
		}
		block := source[start:end]
		protectedTexts := make([]ProtectedText, 0, len(block))
		for _, seg := range block {
			protectedTexts = append(protectedTexts, ProtectText(seg.Text))
		}
		result, err := s.translator.TranslateText(ctx, provider.TranslationRequest{
			SourceLocale: sourceLocale,
			TargetLocale: targetLocale,
			Text:         buildSubtitleTranslationHTMLBlock(protectedTexts),
			MimeType:     "text/html",
		})
		if err != nil {
			return nil, err
		}
		if result == nil {
			return nil, fmt.Errorf("context subtitle translation returned empty result")
		}
		translatedTexts, err := parseSubtitleTranslationHTMLBlock(result.Text, len(block))
		if err != nil {
			return nil, err
		}
		for i, seg := range block {
			out = append(out, models.SubtitleSegment{
				SegmentIndex: seg.SegmentIndex,
				StartMS:      seg.StartMS,
				EndMS:        seg.EndMS,
				Text:         RestoreProtectedText(translatedTexts[i], protectedTexts[i].Spans),
				IsSource:     false,
			})
		}
	}
	return out, nil
}

func (s *SubtitleService) translateSegmentsIndividually(ctx context.Context, source []models.SubtitleSegment, sourceLocale, targetLocale string) ([]models.SubtitleSegment, error) {
	out := make([]models.SubtitleSegment, 0, len(source))
	protectedTexts := make([]ProtectedText, 0, len(source))
	contents := make([]string, 0, len(source))
	for _, seg := range source {
		protected := ProtectText(seg.Text)
		protectedTexts = append(protectedTexts, protected)
		contents = append(contents, protected.Text)
	}
	if batchTranslator, ok := s.translator.(provider.TextBatchTranslator); ok {
		results, err := batchTranslator.TranslateTextBatch(ctx, provider.TranslationBatchRequest{
			SourceLocale: sourceLocale,
			TargetLocale: targetLocale,
			Texts:        contents,
		})
		if err != nil {
			return nil, err
		}
		if len(results) != len(source) {
			return nil, fmt.Errorf("batch translation returned %d results for %d segments", len(results), len(source))
		}
		for i, seg := range source {
			result := results[i]
			if result == nil {
				return nil, fmt.Errorf("batch translation returned empty result for segment %d", i)
			}
			out = append(out, models.SubtitleSegment{
				SegmentIndex: seg.SegmentIndex,
				StartMS:      seg.StartMS,
				EndMS:        seg.EndMS,
				Text:         RestoreProtectedText(result.Text, protectedTexts[i].Spans),
				IsSource:     false,
			})
		}
		return out, nil
	}
	for i, seg := range source {
		result, err := s.translator.TranslateText(ctx, provider.TranslationRequest{
			SourceLocale: sourceLocale,
			TargetLocale: targetLocale,
			Text:         protectedTexts[i].Text,
		})
		if err != nil {
			return nil, err
		}
		if result == nil {
			return nil, fmt.Errorf("translation returned empty result for segment %d", i)
		}
		out = append(out, models.SubtitleSegment{
			SegmentIndex: seg.SegmentIndex,
			StartMS:      seg.StartMS,
			EndMS:        seg.EndMS,
			Text:         RestoreProtectedText(result.Text, protectedTexts[i].Spans),
			IsSource:     false,
		})
	}
	return out, nil
}

func buildSubtitleTranslationHTMLBlock(protectedTexts []ProtectedText) string {
	var b strings.Builder
	b.WriteString(`<div class="vihi-subtitle-translation">`)
	for i, protected := range protectedTexts {
		b.WriteString(`<p data-vihi-seg="`)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`">`)
		b.WriteString(html.EscapeString(protected.Text))
		b.WriteString(`</p>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

func parseSubtitleTranslationHTMLBlock(value string, expected int) ([]string, error) {
	out := make([]string, expected)
	seen := make([]bool, expected)
	matches := subtitleTranslationSegmentPattern.FindAllStringSubmatch(value, -1)
	for _, match := range matches {
		idx, err := strconv.Atoi(match[1])
		if err != nil || idx < 0 || idx >= expected {
			continue
		}
		text := NormalizeText(html.UnescapeString(htmlTagPattern.ReplaceAllString(match[2], " ")))
		if text == "" {
			return nil, fmt.Errorf("context subtitle translation returned empty segment %d", idx)
		}
		out[idx] = text
		seen[idx] = true
	}
	for i, ok := range seen {
		if !ok {
			return nil, fmt.Errorf("context subtitle translation missing segment %d", i)
		}
	}
	return out, nil
}

func (s *SubtitleService) compileAndRegister(ctx context.Context, job *models.SubtitleJob, locale string, isSource bool, segments []models.SubtitleSegment) error {
	body := []byte(vtt.Compile(segments))
	bucket, key, publicURL, err := s.storage.UploadCaption(ctx, job.UserID, job.VideoID, locale, body)
	if err != nil {
		return err
	}
	track, err := s.repo.UpsertTrack(ctx, &models.SubtitleTrack{
		SubtitleJobID: job.ID,
		VideoID:       job.VideoID,
		Locale:        locale,
		IsSource:      isSource,
		FileFormat:    "vtt",
		StorageBucket: bucket,
		StorageKey:    key,
		PublicURL:     publicURL,
		Status:        models.StatusReady,
	})
	if err != nil {
		return err
	}
	if s.registrar != nil {
		return s.registrar.RegisterCaptionTrack(ctx, *track)
	}
	return nil
}

// removeExistingCaptionTracks hides and clears any caption tracks a previous run
// registered for the job. video-service only serves tracks whose status is
// completed/ready, so re-registering each track with a "deleted" status removes it
// from the player without needing a dedicated delete RPC. The matching local
// segments and track rows are cleared too so localization state stays consistent.
func (s *SubtitleService) removeExistingCaptionTracks(ctx context.Context, job *models.SubtitleJob) error {
	tracks, err := s.repo.ListTracksByJob(ctx, job.ID)
	if err != nil {
		return err
	}
	for _, track := range tracks {
		if track == nil || track.Status == models.StatusDeleted {
			continue
		}
		if s.registrar != nil {
			hidden := *track
			hidden.Status = models.StatusDeleted
			if err := s.registrar.RegisterCaptionTrack(ctx, hidden); err != nil {
				return fmt.Errorf("deregister caption track locale=%s: %w", track.Locale, err)
			}
		}
		if err := s.repo.ReplaceSegments(ctx, job.ID, track.Locale, track.IsSource, nil); err != nil {
			return fmt.Errorf("clear segments locale=%s: %w", track.Locale, err)
		}
		track.Status = models.StatusDeleted
		if _, err := s.repo.UpsertTrack(ctx, track); err != nil {
			return fmt.Errorf("mark track deleted locale=%s: %w", track.Locale, err)
		}
	}
	return nil
}

func (s *SubtitleService) failJob(ctx context.Context, jobID uuid.UUID, err error) error {
	reason := err.Error()
	if markErr := s.repo.MarkJobStatus(ctx, jobID, models.StatusFailed, "", &reason); markErr != nil {
		return fmt.Errorf("%w; additionally failed to mark subtitle job failed: %v", err, markErr)
	}
	return err
}

func validateSpeechAudioSource(sourceKey, userID, videoID string) error {
	parts := strings.Split(strings.TrimSpace(sourceKey), "/")
	if len(parts) != 5 ||
		!strings.EqualFold(parts[0], "videos") ||
		!strings.EqualFold(parts[1], strings.TrimSpace(userID)) ||
		!strings.EqualFold(parts[2], strings.TrimSpace(videoID)) ||
		!strings.EqualFold(parts[3], "audio") ||
		!strings.EqualFold(parts[4], "speech.flac") {
		return fmt.Errorf("subtitle source must be speech-ready audio at videos/{userID}/{videoID}/audio/speech.flac")
	}
	return nil
}

func normalizeRequestedLocales(requested []string, supported []string) []string {
	if len(requested) == 0 {
		requested = supported
	}
	supportedSet := make(map[string]struct{}, len(supported))
	for _, locale := range supported {
		supportedSet[NormalizeLocale(locale, "")] = struct{}{}
	}
	out := make([]string, 0, len(requested))
	seen := make(map[string]struct{}, len(requested))
	for _, locale := range requested {
		locale = NormalizeLocale(locale, "")
		if locale == "" {
			continue
		}
		if _, ok := supportedSet[locale]; !ok {
			continue
		}
		if _, ok := seen[locale]; ok {
			continue
		}
		seen[locale] = struct{}{}
		out = append(out, locale)
	}
	return out
}
