package google

import (
	"context"
	"fmt"
	"strings"

	translate "cloud.google.com/go/translate/apiv3"
	translatepb "cloud.google.com/go/translate/apiv3/translatepb"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/locale"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/provider"
)

type TranslateClient struct {
	client   *translate.TranslationClient
	parent   string
	model    string
	provider string
}

func NewTranslateClient(ctx context.Context, cfg config.GoogleConfig) (*TranslateClient, error) {
	if strings.TrimSpace(cfg.ProjectID) == "" {
		return nil, fmt.Errorf("GOOGLE_CLOUD_PROJECT is required")
	}
	location := strings.TrimSpace(cfg.TranslateLocation)
	if location == "" {
		location = "global"
	}
	client, err := translate.NewTranslationClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("create google translation client: %w", err)
	}
	return &TranslateClient{
		client:   client,
		parent:   fmt.Sprintf("projects/%s/locations/%s", cfg.ProjectID, location),
		model:    cfg.TranslateModel,
		provider: models.ProviderGoogleTranslate,
	}, nil
}

func (c *TranslateClient) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Close()
}

func (c *TranslateClient) DetectLanguage(ctx context.Context, text string) (string, error) {
	resp, err := c.client.DetectLanguage(ctx, &translatepb.DetectLanguageRequest{
		Parent:   c.parent,
		Source:   &translatepb.DetectLanguageRequest_Content{Content: text},
		MimeType: "text/plain",
	})
	if err != nil {
		return "", fmt.Errorf("google detect language: %w", err)
	}
	if len(resp.GetLanguages()) == 0 {
		return "", nil
	}
	return resp.GetLanguages()[0].GetLanguageCode(), nil
}

func (c *TranslateClient) TranslateText(ctx context.Context, req provider.TranslationRequest) (*provider.TranslationResult, error) {
	results, err := c.TranslateTextBatch(ctx, provider.TranslationBatchRequest{
		SourceLocale: req.SourceLocale,
		TargetLocale: req.TargetLocale,
		Texts:        []string{req.Text},
		GlossaryID:   req.GlossaryID,
		MimeType:     req.MimeType,
	})
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("google translate returned no translations")
	}
	return results[0], nil
}

func (c *TranslateClient) TranslateTextBatch(ctx context.Context, req provider.TranslationBatchRequest) ([]*provider.TranslationResult, error) {
	results := make([]*provider.TranslationResult, len(req.Texts))
	contents := make([]string, 0, len(req.Texts))
	indexes := make([]int, 0, len(req.Texts))
	for i, text := range req.Texts {
		if strings.TrimSpace(text) == "" {
			results[i] = &provider.TranslationResult{Text: "", Provider: c.provider, ProviderModel: c.model}
			continue
		}
		contents = append(contents, text)
		indexes = append(indexes, i)
	}
	if len(contents) == 0 {
		return results, nil
	}
	mimeType := strings.TrimSpace(req.MimeType)
	if mimeType == "" {
		mimeType = "text/plain"
	}
	translateReq := &translatepb.TranslateTextRequest{
		Parent:             c.parent,
		SourceLanguageCode: locale.GoogleTranslateCode(req.SourceLocale),
		TargetLanguageCode: locale.GoogleTranslateCode(req.TargetLocale),
		MimeType:           mimeType,
		Contents:           contents,
	}
	if c.model != "" {
		translateReq.Model = fmt.Sprintf("%s/models/%s", c.parent, c.model)
	}
	resp, err := c.client.TranslateText(ctx, translateReq)
	if err != nil {
		return nil, fmt.Errorf("google translate text batch: %w", err)
	}
	if len(resp.GetTranslations()) != len(contents) {
		return nil, fmt.Errorf("google translate returned %d translations for %d inputs", len(resp.GetTranslations()), len(contents))
	}
	for i, translation := range resp.GetTranslations() {
		results[indexes[i]] = &provider.TranslationResult{
			Text:          translation.GetTranslatedText(),
			Provider:      c.provider,
			ProviderModel: c.model,
		}
	}
	return results, nil
}
