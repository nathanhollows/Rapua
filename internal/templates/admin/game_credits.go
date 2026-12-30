package templates

import (
	"fmt"
	"math"
	"time"

	"github.com/nathanhollows/Rapua/v8/models"
)

// creditOutlook says whether the quest's codes can all still start.
type creditOutlook struct {
	credits, unused, started int
}

func gameCredits(quest models.Quest, credits int) creditOutlook {
	outlook := creditOutlook{credits: max(credits, 0)}
	for _, run := range quest.Runs {
		if run.HasStarted {
			outlook.started++
		} else {
			outlook.unused++
		}
	}
	return outlook
}

// short means a team holding a code could be turned away. Unused codes can
// include spares, so this is a warning and not a fault.
func (o creditOutlook) short() bool { return o.credits < o.unused }

// warns reports whether a shortage takes over the line.
func (o creditOutlook) warns() bool { return o.credits == 0 || o.short() }

func (o creditOutlook) shortage() string {
	return fmt.Sprintf("You only have %s for %s.", counted(o.credits, "credit"), counted(o.unused, "unused code"))
}

// teams counts those playing, or the codes waiting when none has started.
func (o creditOutlook) teams() string {
	switch {
	case o.started == 1:
		return "1 team has started"
	case o.started > 1:
		return fmt.Sprintf("%d teams have started", o.started)
	case o.unused == 1:
		return "1 code is ready"
	}
	return fmt.Sprintf("%d codes are ready", o.unused)
}

func counted(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

const hoursPerDay = 24

// daysToRefill counts to the first of next month, rounding up so that the last
// day does not read as none.
func daysToRefill(now time.Time) int {
	next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location())
	return int(math.Ceil(next.Sub(now).Hours() / hoursPerDay))
}
