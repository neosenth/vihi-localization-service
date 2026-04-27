package service

import "testing"

func TestProtectTextDoesNotProtectNormalThreeLetterWords(t *testing.T) {
	t.Parallel()

	protected := ProtectText("See the winding of our transformers for reliability you can trust and perform.")

	if protected.Text != "See the winding of our transformers for reliability you can trust and perform." {
		t.Fatalf("protected text = %q, want original text", protected.Text)
	}
	if len(protected.Spans) != 0 {
		t.Fatalf("protected spans = %#v, want no spans for normal words", protected.Spans)
	}
}

func TestProtectTextStillProtectsURLsHandlesAndUppercaseAcronyms(t *testing.T) {
	t.Parallel()

	protected := ProtectText("Visit HTTPS://example.com, tag @vihi, and enter OTP for the PCB.")

	wantSpans := []string{"HTTPS://example.com,", "@vihi", "OTP", "PCB"}
	if len(protected.Spans) != len(wantSpans) {
		t.Fatalf("protected spans = %#v, want %d spans", protected.Spans, len(wantSpans))
	}
	for i, want := range wantSpans {
		if protected.Spans[i].Value != want {
			t.Fatalf("span %d = %q, want %q", i, protected.Spans[i].Value, want)
		}
	}

	restored := RestoreProtectedText(protected.Text, protected.Spans)
	if restored != "Visit HTTPS://example.com, tag @vihi, and enter OTP for the PCB." {
		t.Fatalf("restored text = %q", restored)
	}
}
