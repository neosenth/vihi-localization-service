package service

import (
	"testing"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/provider"
)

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
