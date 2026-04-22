package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	localizationv1 "git.xsenth.com/neosenth/vihi-gen-go/localization/v1"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/provider"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/repository"
	"github.com/google/uuid"
)

type LocalizationService struct {
	cfg        config.LocalizationConfig
	textRepo   *repository.TextRepository
	subRepo    *repository.SubtitleRepository
	detector   provider.LanguageDetector
	translator provider.TextTranslator
}

func NewLocalizationService(
	cfg config.LocalizationConfig,
	textRepo *repository.TextRepository,
	subRepo *repository.SubtitleRepository,
	detector provider.LanguageDetector,
	translator provider.TextTranslator,
) *LocalizationService {
	return &LocalizationService{cfg: cfg, textRepo: textRepo, subRepo: subRepo, detector: detector, translator: translator}
}

func (s *LocalizationService) UpsertTextResource(ctx context.Context, event models.TextUpsertEvent) (*models.TextResource, error) {
	sourceText := NormalizeText(event.SourceText)
	if sourceText == "" {
		return nil, fmt.Errorf("source text is required")
	}
	if len([]rune(sourceText)) > s.cfg.MaxTextLength {
		return nil, fmt.Errorf("source text exceeds max length")
	}
	sourceLocale := NormalizeLocale(event.SourceLocale, "")
	if sourceLocale == "" && s.detector != nil {
		detected, err := s.detector.DetectLanguage(ctx, sourceText)
		if err != nil {
			return nil, fmt.Errorf("detect source language: %w", err)
		}
		sourceLocale = NormalizeLocale(detected, s.cfg.DefaultLocale)
	}
	sourceLocale = NormalizeLocale(sourceLocale, s.cfg.DefaultLocale)
	hash := HashText(sourceLocale, sourceText, s.cfg.NormalizationVersion)
	return s.textRepo.UpsertResource(ctx, &models.TextResource{
		ResourceType:         strings.TrimSpace(event.ResourceType),
		ResourceID:           strings.TrimSpace(event.ResourceID),
		FieldName:            strings.TrimSpace(event.FieldName),
		OwnerService:         strings.TrimSpace(event.OwnerService),
		SourceLocale:         sourceLocale,
		SourceText:           sourceText,
		SourceTextHash:       hash,
		NormalizationVersion: s.cfg.NormalizationVersion,
		Status:               models.StatusPending,
	})
}

func (s *LocalizationService) DeleteTextResource(ctx context.Context, key models.TextResourceKey) error {
	return s.textRepo.DeleteResource(ctx, key)
}

func (s *LocalizationService) ResolveText(ctx context.Context, key models.TextResourceKey, viewerLocale string) (*commonv1.LocalizedText, error) {
	resource, err := s.textRepo.GetResource(ctx, key)
	if err != nil {
		return nil, err
	}
	return s.resolveResource(ctx, resource, viewerLocale)
}

func (s *LocalizationService) BatchResolveText(ctx context.Context, keys []models.TextResourceKey, viewerLocale string) ([]*localizationv1.BatchResolvedText, error) {
	out := make([]*localizationv1.BatchResolvedText, len(keys))
	type resourceEntry struct {
		index    int
		resource *models.TextResource
	}
	resourcesByKey, err := s.textRepo.GetResourcesByKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	resources := make([]resourceEntry, 0, len(keys))
	for i, key := range keys {
		resource := resourcesByKey[key]
		if resource == nil {
			out[i] = &localizationv1.BatchResolvedText{Key: protoKey(key), Text: fallbackLocalizedText("", viewerLocale, "")}
			continue
		}
		resources = append(resources, resourceEntry{index: i, resource: resource})
	}
	locale := NormalizeLocale(viewerLocale, s.cfg.DefaultLocale)
	ids := make([]uuid.UUID, 0, len(resources))
	for _, entry := range resources {
		ids = append(ids, entry.resource.ID)
	}
	translations, err := s.textRepo.GetTranslationsByResourceIDs(ctx, ids, locale)
	if err != nil {
		return nil, err
	}
	for _, entry := range resources {
		resource := entry.resource
		text := localizedTextFrom(resource, translations[resource.ID], locale)
		out[entry.index] = &localizationv1.BatchResolvedText{Key: protoKey(models.TextResourceKey{
			ResourceType: resource.ResourceType,
			ResourceID:   resource.ResourceID,
			FieldName:    resource.FieldName,
		}), Text: text}
	}
	return out, nil
}

func (s *LocalizationService) TranslateResource(ctx context.Context, resource *models.TextResource) error {
	if s.translator == nil {
		return nil
	}
	for _, targetLocale := range s.cfg.SupportedLocales {
		targetLocale = NormalizeLocale(targetLocale, s.cfg.DefaultLocale)
		if targetLocale == "" || targetLocale == resource.SourceLocale {
			continue
		}
		if reusable, err := s.textRepo.FindReusableTranslation(ctx, resource.SourceTextHash, resource.SourceLocale, targetLocale, s.cfg.GlossaryVersion); err != nil {
			return err
		} else if reusable != nil {
			_, err := s.textRepo.UpsertTranslation(ctx, &models.TextTranslation{
				TextResourceID:           resource.ID,
				TargetLocale:             targetLocale,
				TranslatedText:           reusable.TranslatedText,
				Provider:                 reusable.Provider,
				ProviderModel:            reusable.ProviderModel,
				GlossaryVersion:          s.cfg.GlossaryVersion,
				TranslationMemoryVersion: "source_hash",
				Status:                   models.StatusReady,
			})
			if err != nil {
				return err
			}
			continue
		}
		protected := ProtectText(resource.SourceText)
		result, err := s.translator.TranslateText(ctx, provider.TranslationRequest{
			SourceLocale: resource.SourceLocale,
			TargetLocale: targetLocale,
			Text:         protected.Text,
		})
		if err != nil {
			reason := err.Error()
			_, _ = s.textRepo.UpsertTranslation(ctx, &models.TextTranslation{
				TextResourceID:  resource.ID,
				TargetLocale:    targetLocale,
				GlossaryVersion: s.cfg.GlossaryVersion,
				Status:          models.StatusFailed,
				FailureReason:   &reason,
			})
			continue
		}
		_, err = s.textRepo.UpsertTranslation(ctx, &models.TextTranslation{
			TextResourceID:           resource.ID,
			TargetLocale:             targetLocale,
			TranslatedText:           RestoreProtectedText(result.Text, protected.Spans),
			Provider:                 result.Provider,
			ProviderModel:            result.ProviderModel,
			GlossaryVersion:          s.cfg.GlossaryVersion,
			TranslationMemoryVersion: "source_hash",
			Status:                   models.StatusReady,
		})
		if err != nil {
			return err
		}
	}
	return s.textRepo.MarkResourceStatus(ctx, resource.ID, models.StatusReady)
}

func (s *LocalizationService) resolveResource(ctx context.Context, resource *models.TextResource, viewerLocale string) (*commonv1.LocalizedText, error) {
	locale := NormalizeLocale(viewerLocale, s.cfg.DefaultLocale)
	if locale == resource.SourceLocale {
		return localizedTextFrom(resource, nil, locale), nil
	}
	translation, err := s.textRepo.GetTranslation(ctx, resource.ID, locale)
	if errors.Is(err, sql.ErrNoRows) {
		return localizedTextFrom(resource, nil, locale), nil
	}
	if err != nil {
		return nil, err
	}
	return localizedTextFrom(resource, translation, locale), nil
}

func localizedTextFrom(resource *models.TextResource, translation *models.TextTranslation, viewerLocale string) *commonv1.LocalizedText {
	if resource == nil {
		return fallbackLocalizedText("", viewerLocale, "")
	}
	text := &commonv1.LocalizedText{
		SourceLocale:  resource.SourceLocale,
		DisplayLocale: viewerLocale,
		SourceText:    resource.SourceText,
		DisplayText:   resource.SourceText,
		IsTranslated:  false,
		Availability:  commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_SOURCE,
	}
	if translation == nil {
		if viewerLocale != "" && viewerLocale != resource.SourceLocale {
			text.Availability = commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_PENDING
		}
		return text
	}
	if translation.Status == models.StatusReady && strings.TrimSpace(translation.TranslatedText) != "" {
		text.DisplayText = translation.TranslatedText
		text.IsTranslated = true
		text.Availability = commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_TRANSLATED
		return text
	}
	if translation.Status == models.StatusFailed {
		text.Availability = commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_FAILED
		return text
	}
	text.Availability = commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_PENDING
	return text
}

func fallbackLocalizedText(sourceLocale, displayLocale, sourceText string) *commonv1.LocalizedText {
	return &commonv1.LocalizedText{
		SourceLocale:  sourceLocale,
		DisplayLocale: displayLocale,
		SourceText:    sourceText,
		DisplayText:   sourceText,
		Availability:  commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_PENDING,
	}
}

func protoKey(key models.TextResourceKey) *localizationv1.TextResourceKey {
	return &localizationv1.TextResourceKey{
		ResourceType: key.ResourceType,
		ResourceId:   key.ResourceID,
		FieldName:    key.FieldName,
	}
}
