package priority

import (
	"math"
	"time"

	"github.com/asriel-dev-apps/specto/internal/store"
)

func Score(item store.ReviewItem, ann *store.Annotation, now time.Time) float64 {
	risk := 0.4
	if ann != nil && len(ann.Risks) > 0 {
		risk = 0
		for _, r := range ann.Risks {
			if v := severityValue(r.Severity); v > risk {
				risk = v
			}
		}
	}
	ci := ciValue(item.CIState)
	size := math.Min(1, math.Log10(float64(item.SizeAdded+item.SizeDeleted+1))/4)
	age := 0.0
	if item.UpdatedAt > 0 {
		age = math.Min(1, now.Sub(time.Unix(item.UpdatedAt, 0)).Hours()/48)
	}
	return 40*risk + 20*ci + 25*size + 15*age
}

func severityValue(s string) float64 {
	switch s {
	case "critical":
		return 1.0
	case "high":
		return 0.8
	case "medium":
		return 0.5
	case "low":
		return 0.2
	default:
		return 0.4
	}
}

func ciValue(s string) float64 {
	switch s {
	case "FAILURE":
		return 1.0
	case "PENDING":
		return 0.5
	case "":
		return 0.4
	case "SUCCESS":
		return 0.2
	default:
		return 0.4
	}
}
