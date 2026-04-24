package google

import (
	"reflect"
	"testing"
)

func TestSpeechLanguageCodesPreferredFirstAndDedupe(t *testing.T) {
	got := speechLanguageCodes("hi-IN", []string{"en-IN", "hi", "ta_IN", "unsupported"})
	want := []string{"hi-IN", "en-IN", "ta-IN"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("speechLanguageCodes() = %#v, want %#v", got, want)
	}
}

func TestSpeechLanguageCodesUnsupportedCandidatesDoNotAddDefault(t *testing.T) {
	got := speechLanguageCodes("hi-IN", []string{"unsupported"})
	want := []string{"hi-IN"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("speechLanguageCodes() = %#v, want %#v", got, want)
	}
}
