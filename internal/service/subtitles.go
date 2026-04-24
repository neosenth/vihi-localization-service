package service

import (
	"context"
	"fmt"
	"path/filepath"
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

type CaptionRegistrar interface {
	RegisterCaptionTrack(ctx context.Context, track models.SubtitleTrack) error
}

type SubtitleService struct {
	cfg         config.LocalizationConfig
	repo        *repository.SubtitleRepository
	translator  provider.TextTranslator
	transcriber provider.TranscriptProvider
	storage     *storage.MediaStorage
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
	return s.repo.UpsertJob(ctx, &models.SubtitleJob{
		VideoID:           strings.TrimSpace(event.VideoID),
		UserID:            strings.TrimSpace(event.UserID),
		SourceMediaBucket: strings.TrimSpace(event.SourceBucket),
		SourceMediaKey:    strings.TrimSpace(event.SourceKey),
		DetectedLocale:    NormalizeLocale(event.SourceLocale, ""),
		RequestedLocales:  pq.StringArray(locales),
		Status:            models.StatusPending,
		Provider:          models.ProviderGoogleSpeech,
	})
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
	sourceSegments := make([]models.SubtitleSegment, 0, len(transcript.Segments))
	for i, seg := range transcript.Segments {
		sourceSegments = append(sourceSegments, models.SubtitleSegment{
			SegmentIndex: i,
			StartMS:      seg.StartMS,
			EndMS:        seg.EndMS,
			Text:         NormalizeText(seg.Text),
			IsSource:     true,
		})
	}
	if len(sourceSegments) == 0 {
		err := fmt.Errorf("no speech segments detected")
		return s.failJob(ctx, job.ID, err)
	}
	if err := s.repo.ReplaceSegments(runCtx, job.ID, sourceLocale, true, sourceSegments); err != nil {
		return s.failJob(ctx, job.ID, err)
	}
	if err := s.compileAndRegister(runCtx, job, sourceLocale, true, sourceSegments); err != nil {
		return s.failJob(ctx, job.ID, err)
	}
	for _, locale := range normalizeRequestedLocales(job.RequestedLocales, s.cfg.SupportedLocales) {
		if locale == sourceLocale {
			continue
		}
		translated, err := s.translateSegments(runCtx, sourceSegments, sourceLocale, locale)
		if err != nil {
			return s.failJob(ctx, job.ID, err)
		}
		if err := s.repo.ReplaceSegments(runCtx, job.ID, locale, false, translated); err != nil {
			return s.failJob(ctx, job.ID, err)
		}
		if err := s.compileAndRegister(runCtx, job, locale, false, translated); err != nil {
			return s.failJob(ctx, job.ID, err)
		}
	}
	return s.repo.MarkJobStatus(ctx, job.ID, models.StatusReady, sourceLocale, nil)
}

func transcriptRequestForSpeech(gcsURI, preferredLocale string) provider.TranscriptRequest {
	return provider.TranscriptRequest{
		GCSURI:          gcsURI,
		PreferredLocale: preferredLocale,
	}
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
