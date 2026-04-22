package vtt

import (
	"fmt"
	"sort"
	"strings"

	"git.xsenth.com/neosenth/vihi-localization-service/internal/models"
)

func Compile(segments []models.SubtitleSegment) string {
	sort.SliceStable(segments, func(i, j int) bool {
		return segments[i].SegmentIndex < segments[j].SegmentIndex
	})
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, seg := range segments {
		if strings.TrimSpace(seg.Text) == "" || seg.EndMS <= seg.StartMS {
			continue
		}
		b.WriteString(formatTime(seg.StartMS))
		b.WriteString(" --> ")
		b.WriteString(formatTime(seg.EndMS))
		b.WriteString("\n")
		b.WriteString(strings.TrimSpace(seg.Text))
		b.WriteString("\n\n")
	}
	return b.String()
}

func formatTime(ms int) string {
	if ms < 0 {
		ms = 0
	}
	hours := ms / 3600000
	ms %= 3600000
	minutes := ms / 60000
	ms %= 60000
	seconds := ms / 1000
	millis := ms % 1000
	return fmt.Sprintf("%02d:%02d:%02d.%03d", hours, minutes, seconds, millis)
}
