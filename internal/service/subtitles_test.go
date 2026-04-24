package service

import "testing"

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
