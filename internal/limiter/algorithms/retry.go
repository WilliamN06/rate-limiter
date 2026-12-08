package algorithms

import (
	"math"
	"time"
)

// retryAfterSeconds converts a wait time to whole seconds, rounding up so a
// client is never told to retry before the limit has actually reset.
func retryAfterSeconds(wait time.Duration) int {
	if wait <= 0 {
		return 0
	}
	return int(math.Ceil(wait.Seconds()))
}
