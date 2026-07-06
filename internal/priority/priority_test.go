package priority

import (
	"sort"
	"testing"
	"time"

	"github.com/asriel-dev-apps/specto/internal/store"
)

func TestScoreGoldenInputs(t *testing.T) {
	now := time.Unix(48*3600, 0)
	base := store.ReviewItem{SizeAdded: 9, SizeDeleted: 0, UpdatedAt: 0}

	critical := Score(base, &store.Annotation{Risks: []store.Risk{{Severity: "critical"}}}, now)
	high := Score(base, &store.Annotation{Risks: []store.Risk{{Severity: "high"}}}, now)
	if critical <= high {
		t.Fatalf("critical=%f high=%f", critical, high)
	}

	failure := Score(store.ReviewItem{CIState: "FAILURE", UpdatedAt: now.Unix()}, nil, now)
	success := Score(store.ReviewItem{CIState: "SUCCESS", UpdatedAt: now.Unix()}, nil, now)
	if failure-success != 16 {
		t.Fatalf("failure-success=%f, want 16", failure-success)
	}

	neutral := Score(store.ReviewItem{UpdatedAt: now.Unix()}, nil, now)
	wantNeutral := 40*0.4 + 20*0.4
	if neutral != wantNeutral {
		t.Fatalf("neutral=%f, want %f", neutral, wantNeutral)
	}
}

func TestSnoozedSortsLast(t *testing.T) {
	snoozedAt := int64(10)
	items := []store.ReviewItem{
		{Ref: "snoozed-high", PriorityScore: 100, SnoozedAt: &snoozedAt, UpdatedAt: 30},
		{Ref: "active-low", PriorityScore: 10, UpdatedAt: 20},
		{Ref: "active-high", PriorityScore: 90, UpdatedAt: 10},
	}
	sort.Slice(items, func(i, j int) bool {
		if (items[i].SnoozedAt != nil) != (items[j].SnoozedAt != nil) {
			return items[i].SnoozedAt == nil
		}
		if items[i].PriorityScore != items[j].PriorityScore {
			return items[i].PriorityScore > items[j].PriorityScore
		}
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	if items[0].Ref != "active-high" || items[2].Ref != "snoozed-high" {
		t.Fatalf("order=%#v", items)
	}
}
