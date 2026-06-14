package service

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/locale"
)

var protectedSpanPattern = regexp.MustCompile(`(?i:https?://\S+|www\.\S+)|[@#][\p{L}\p{N}_]+|\b[A-Z]{3}\b|\b\d[\d\s()+-]{5,}\d\b`)

type ProtectedSpan struct {
	Placeholder string
	Value       string
}

type ProtectedText struct {
	Text  string
	Spans []ProtectedSpan
}

func NormalizeLocale(value, fallback string) string {
	return locale.Normalize(value, fallback)
}

func NormalizeText(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

// hasSpeechContent reports whether text plausibly contains spoken words rather
// than an ASR hallucination on non-speech audio. Speech recognizers (Chirp 2)
// frequently decode music/ambient noise/silence into bare digit strings such as
// "3123000000"; requiring at least one alphabetic rune deterministically rejects
// those while keeping legitimate cues that mix letters and digits ("Call 911").
func hasSpeechContent(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func HashText(locale, text string, normalizationVersion int) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		NormalizeLocale(locale, ""),
		NormalizeText(text),
		strconv.Itoa(normalizationVersion),
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func ProtectText(text string) ProtectedText {
	matches := protectedSpanPattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return ProtectedText{Text: text}
	}
	var b strings.Builder
	spans := make([]ProtectedSpan, 0, len(matches))
	last := 0
	for i, match := range matches {
		start, end := match[0], match[1]
		if start < last {
			continue
		}
		placeholder := "[[VIHI_PROTECTED_" + strconvItoa(i) + "]]"
		b.WriteString(text[last:start])
		b.WriteString(placeholder)
		spans = append(spans, ProtectedSpan{Placeholder: placeholder, Value: text[start:end]})
		last = end
	}
	b.WriteString(text[last:])
	return ProtectedText{Text: b.String(), Spans: spans}
}

func RestoreProtectedText(text string, spans []ProtectedSpan) string {
	for _, span := range spans {
		text = strings.ReplaceAll(text, span.Placeholder, span.Value)
	}
	return text
}

func strconvItoa(v int) string {
	if v == 0 {
		return "0"
	}
	digits := [20]byte{}
	i := len(digits)
	for v > 0 {
		i--
		digits[i] = byte('0' + v%10)
		v /= 10
	}
	return string(digits[i:])
}
