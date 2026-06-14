package google

import (
	"context"
	"fmt"
	"strings"

	speechv2 "cloud.google.com/go/speech/apiv2"
	speechv2pb "cloud.google.com/go/speech/apiv2/speechpb"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/config"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/locale"
	"git.xsenth.com/neosenth/vihi-localization-service/internal/provider"
	"google.golang.org/api/option"
	"google.golang.org/protobuf/types/known/durationpb"
)

type SpeechClient struct {
	client     *speechv2.Client
	recognizer string
	model      string
}

func NewSpeechClient(ctx context.Context, cfg config.GoogleConfig) (*SpeechClient, error) {
	if strings.TrimSpace(cfg.ProjectID) == "" {
		return nil, fmt.Errorf("GOOGLE_CLOUD_PROJECT is required")
	}
	location := strings.TrimSpace(cfg.SpeechLocation)
	if location == "" {
		location = "asia-southeast1"
	}
	opts := make([]option.ClientOption, 0, 1)
	if endpoint := speechEndpointForLocation(location, cfg.SpeechEndpoint); endpoint != "" {
		opts = append(opts, option.WithEndpoint(endpoint))
	}
	client, err := speechv2.NewClient(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("create google speech client: %w", err)
	}
	model := strings.TrimSpace(cfg.SpeechModel)
	if model == "" {
		model = "chirp_2"
	}
	return &SpeechClient{
		client:     client,
		recognizer: fmt.Sprintf("projects/%s/locations/%s/recognizers/_", cfg.ProjectID, location),
		model:      model,
	}, nil
}

func (c *SpeechClient) Close() error {
	if c == nil {
		return nil
	}
	var err error
	if c.client != nil {
		err = c.client.Close()
	}
	return err
}

func (c *SpeechClient) Transcribe(ctx context.Context, req provider.TranscriptRequest) (*provider.TranscriptResult, error) {
	appLocale := locale.Normalize(req.PreferredLocale, locale.Default)
	speechLocales := speechLanguageCodes(appLocale, req.CandidateLocales)
	op, err := c.client.BatchRecognize(ctx, &speechv2pb.BatchRecognizeRequest{
		Recognizer: c.recognizer,
		Config: &speechv2pb.RecognitionConfig{
			DecodingConfig: &speechv2pb.RecognitionConfig_AutoDecodingConfig{
				AutoDecodingConfig: &speechv2pb.AutoDetectDecodingConfig{},
			},
			LanguageCodes: speechLocales,
			Model:         c.model,
			Features: &speechv2pb.RecognitionFeatures{
				EnableAutomaticPunctuation: true,
				EnableWordTimeOffsets:      true,
			},
		},
		Files: []*speechv2pb.BatchRecognizeFileMetadata{
			{
				AudioSource: &speechv2pb.BatchRecognizeFileMetadata_Uri{Uri: req.GCSURI},
			},
		},
		RecognitionOutputConfig: &speechv2pb.RecognitionOutputConfig{
			Output: &speechv2pb.RecognitionOutputConfig_InlineResponseConfig{
				InlineResponseConfig: &speechv2pb.InlineOutputConfig{},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("google batch recognize: %w", err)
	}
	resp, err := op.Wait(ctx)
	if err != nil {
		return nil, fmt.Errorf("wait for google batch recognize: %w", err)
	}
	segments := make([]provider.TranscriptSegment, 0)
	detectedLocale := ""
	for _, result := range resp.GetResults() {
		transcript := result.GetInlineResult().GetTranscript()
		for _, speechResult := range transcript.GetResults() {
			if detectedLocale == "" {
				detectedLocale = locale.Normalize(speechResult.GetLanguageCode(), "")
			}
			if len(speechResult.GetAlternatives()) == 0 {
				continue
			}
			alternative := speechResult.GetAlternatives()[0]
			text := strings.TrimSpace(alternative.GetTranscript())
			if text == "" {
				continue
			}
			start, end := wordBoundsMS(alternative.GetWords())
			if end <= start {
				end = resultEndMS(speechResult.GetResultEndOffset())
				if end <= start {
					end = start + 2500
				}
			}
			segments = append(segments, transcriptSegmentsFromWords(text, alternative.GetWords(), start, end, alternative.GetConfidence())...)
		}
	}
	return &provider.TranscriptResult{DetectedLocale: locale.Normalize(detectedLocale, appLocale), Segments: segments}, nil
}

func speechLanguageCodes(preferred string, candidates []string) []string {
	preferred = locale.Normalize(preferred, locale.Default)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(candidates)+1)
	add := func(value string) {
		appCode := locale.Normalize(value, "")
		if appCode == "" {
			return
		}
		code := locale.GoogleSpeechCode(appCode)
		if _, ok := seen[code]; ok {
			return
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	add(preferred)
	for _, candidate := range candidates {
		add(candidate)
	}
	if len(out) == 0 {
		add(locale.Default)
	}
	return out
}

func speechEndpointForLocation(location, override string) string {
	if endpoint := strings.TrimSpace(override); endpoint != "" {
		return endpoint
	}
	location = strings.TrimSpace(location)
	if location == "" || strings.EqualFold(location, "global") {
		return ""
	}
	return fmt.Sprintf("%s-speech.googleapis.com:443", location)
}

func wordBoundsMS(words []*speechv2pb.WordInfo) (int, int) {
	if len(words) == 0 {
		return 0, 0
	}
	start := durationMS(words[0].GetStartOffset())
	end := durationMS(words[len(words)-1].GetEndOffset())
	return start, end
}

func transcriptSegmentsFromWords(text string, words []*speechv2pb.WordInfo, fallbackStart, fallbackEnd int, altConfidence float32) []provider.TranscriptSegment {
	const (
		maxCueDurationMS = 4500
		maxCueChars      = 56
		maxCueWords      = 10
	)
	usableWords := make([]*speechv2pb.WordInfo, 0, len(words))
	for _, word := range words {
		if word == nil || strings.TrimSpace(word.GetWord()) == "" {
			continue
		}
		start := durationMS(word.GetStartOffset())
		end := durationMS(word.GetEndOffset())
		if end <= start {
			continue
		}
		usableWords = append(usableWords, word)
	}
	if len(usableWords) == 0 {
		return []provider.TranscriptSegment{{StartMS: fallbackStart, EndMS: fallbackEnd, Text: text, Confidence: altConfidence}}
	}

	out := make([]provider.TranscriptSegment, 0, len(usableWords)/maxCueWords+1)
	groupStart := 0
	for groupStart < len(usableWords) {
		groupEnd := groupStart
		groupText := ""
		for groupEnd < len(usableWords) {
			nextWord := strings.TrimSpace(usableWords[groupEnd].GetWord())
			nextText := appendCaptionWord(groupText, nextWord)
			startMS := durationMS(usableWords[groupStart].GetStartOffset())
			endMS := durationMS(usableWords[groupEnd].GetEndOffset())
			wordCount := groupEnd - groupStart + 1
			shouldBreak := wordCount >= maxCueWords ||
				len([]rune(nextText)) >= maxCueChars ||
				endMS-startMS >= maxCueDurationMS ||
				(sentenceBoundary(nextWord) && wordCount >= 3)
			groupText = nextText
			groupEnd++
			if shouldBreak {
				break
			}
		}
		startMS := durationMS(usableWords[groupStart].GetStartOffset())
		endMS := durationMS(usableWords[groupEnd-1].GetEndOffset())
		out = append(out, provider.TranscriptSegment{
			StartMS:    startMS,
			EndMS:      endMS,
			Text:       strings.TrimSpace(groupText),
			Confidence: wordGroupConfidence(usableWords[groupStart:groupEnd], altConfidence),
		})
		groupStart = groupEnd
	}
	if len(out) == 0 {
		return []provider.TranscriptSegment{{StartMS: fallbackStart, EndMS: fallbackEnd, Text: text, Confidence: altConfidence}}
	}
	return out
}

// wordGroupConfidence averages the per-word confidence for a cue, falling back to
// the alternative-level confidence when Google does not populate word confidences
// (e.g. some Chirp configurations report 0 for every word).
func wordGroupConfidence(words []*speechv2pb.WordInfo, altConfidence float32) float32 {
	var sum float32
	var count int
	for _, word := range words {
		if c := word.GetConfidence(); c > 0 {
			sum += c
			count++
		}
	}
	if count == 0 {
		return altConfidence
	}
	return sum / float32(count)
}

func appendCaptionWord(text, word string) string {
	if text == "" {
		return word
	}
	if strings.HasPrefix(word, ".") || strings.HasPrefix(word, ",") || strings.HasPrefix(word, "?") || strings.HasPrefix(word, "!") {
		return text + word
	}
	return text + " " + word
}

func sentenceBoundary(word string) bool {
	word = strings.TrimSpace(word)
	return strings.HasSuffix(word, ".") || strings.HasSuffix(word, "?") || strings.HasSuffix(word, "!")
}

func resultEndMS(d *durationpb.Duration) int {
	return durationMS(d)
}

func durationMS(d *durationpb.Duration) int {
	if d == nil {
		return 0
	}
	return int(d.AsDuration().Milliseconds())
}
