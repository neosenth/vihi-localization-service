package google

import (
	"reflect"
	"testing"
	"time"

	speechv2pb "cloud.google.com/go/speech/apiv2/speechpb"
	"google.golang.org/protobuf/types/known/durationpb"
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

func TestSpeechEndpointForLocation(t *testing.T) {
	tests := []struct {
		name     string
		location string
		override string
		want     string
	}{
		{name: "global uses default endpoint", location: "global", want: ""},
		{name: "empty uses default endpoint", location: "", want: ""},
		{name: "regional derives endpoint", location: "asia-southeast1", want: "asia-southeast1-speech.googleapis.com:443"},
		{name: "override wins", location: "asia-southeast1", override: "custom-speech.example:443", want: "custom-speech.example:443"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := speechEndpointForLocation(tt.location, tt.override); got != tt.want {
				t.Fatalf("speechEndpointForLocation() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWordBoundsMS(t *testing.T) {
	gotStart, gotEnd := wordBoundsMS([]*speechv2pb.WordInfo{
		{
			StartOffset: durationpb.New(1200 * time.Millisecond),
			EndOffset:   durationpb.New(1700 * time.Millisecond),
		},
		{
			StartOffset: durationpb.New(1800 * time.Millisecond),
			EndOffset:   durationpb.New(2500 * time.Millisecond),
		},
	})
	if gotStart != 1200 || gotEnd != 2500 {
		t.Fatalf("wordBoundsMS() = (%d, %d), want (1200, 2500)", gotStart, gotEnd)
	}
}
