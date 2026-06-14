package google

import (
	"reflect"
	"testing"
	"time"

	speechv2pb "cloud.google.com/go/speech/apiv2/speechpb"
	"google.golang.org/protobuf/types/known/durationpb"
)

func TestSpeechLanguageCodesPreferredFirstAndDedupe(t *testing.T) {
	got := speechLanguageCodes("or-IN", []string{"en-IN", "or", "ta_IN", "unsupported"})
	want := []string{"or-IN", "en-IN", "ta-IN"}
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

func TestTranscriptSegmentsFromWordsChunksBySentenceTiming(t *testing.T) {
	segments := transcriptSegmentsFromWords(
		"My laptop is very slow. I need someone to fix it.",
		[]*speechv2pb.WordInfo{
			wordInfo("My", 0, 300),
			wordInfo("laptop", 300, 800),
			wordInfo("is", 800, 1000),
			wordInfo("very", 1000, 1300),
			wordInfo("slow.", 1300, 1900),
			wordInfo("I", 2400, 2600),
			wordInfo("need", 2600, 3000),
			wordInfo("someone", 3000, 3600),
			wordInfo("to", 3600, 3800),
			wordInfo("fix", 3800, 4200),
			wordInfo("it.", 4200, 4700),
		},
		0,
		4700,
		0.9,
	)

	if len(segments) != 2 {
		t.Fatalf("len(segments) = %d, want 2: %#v", len(segments), segments)
	}
	if segments[0].Text != "My laptop is very slow." || segments[0].StartMS != 0 || segments[0].EndMS != 1900 {
		t.Fatalf("first segment = %#v", segments[0])
	}
	if segments[1].Text != "I need someone to fix it." || segments[1].StartMS != 2400 || segments[1].EndMS != 4700 {
		t.Fatalf("second segment = %#v", segments[1])
	}
}

func wordInfo(word string, startMS, endMS int) *speechv2pb.WordInfo {
	return &speechv2pb.WordInfo{
		Word:        word,
		StartOffset: durationpb.New(time.Duration(startMS) * time.Millisecond),
		EndOffset:   durationpb.New(time.Duration(endMS) * time.Millisecond),
	}
}
