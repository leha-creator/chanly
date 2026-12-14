package app

import (
	"testing"
	"time"

	"github.com/leha-creator/chanly/internal/placement/domain"
)

func TestAdminPublishFrom(t *testing.T) {
	start := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC)
	p := domain.Placement{WindowStart: start, TimeFrom: 600}
	want := time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC)
	if got := adminPublishFrom(p); !got.Equal(want) {
		t.Fatalf("10:00 MSK: got %v, want %v", got, want)
	}
	scheduled := want.Add(time.Hour)
	p.PublishAt = &scheduled
	if !adminPublishFrom(p).Equal(scheduled) {
		t.Fatal("expected scheduled time")
	}
	actual := scheduled.Add(time.Minute)
	p.PublishedAt = &actual
	if !adminPublishFrom(p).Equal(actual) {
		t.Fatal("expected actual publication time")
	}
}
