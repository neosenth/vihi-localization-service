package locale

import "testing"

func TestNormalizeCanonicalIndiaLocales(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"en":    "en-IN",
		"en-in": "en-IN",
		"en_IN": "en-IN",
		"EN-in": "en-IN",
		"hi":    "hi-IN",
		"ta-IN": "ta-IN",
		"ml_US": "ml-IN",
	}
	for input, want := range cases {
		if got := Normalize(input, Default); got != want {
			t.Fatalf("Normalize(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestProviderLocaleAdapters(t *testing.T) {
	t.Parallel()

	if got := GoogleSpeechCode("hi"); got != "hi-IN" {
		t.Fatalf("GoogleSpeechCode(hi) = %q", got)
	}
	if got := GoogleTranslateCode("hi-IN"); got != "hi" {
		t.Fatalf("GoogleTranslateCode(hi-IN) = %q", got)
	}
	if got := GoogleTranslateCode("en-IN"); got != "en" {
		t.Fatalf("GoogleTranslateCode(en-IN) = %q", got)
	}
}
