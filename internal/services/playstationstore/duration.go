package playstationstore

import (
	"math"
	"regexp"
	"strconv"
)

// durationRE matches ISO 8601 durations of the form PTxHxMxS.
// Days and larger units are not produced by the Sony API and are not supported.
var durationRE = regexp.MustCompile(`^PT(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?$`)

// parseDurationFractionalHours parses an ISO 8601 duration string such as
// "PT340H46M13S" and returns hours as H + M/60. Seconds are intentionally
// dropped — the display layer buckets to half-hours, so second-level
// precision is invisible end-to-end. Returns 0 for unrecognised input.
func parseDurationFractionalHours(s string) float64 {
	m := durationRE.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	h, _ := strconv.Atoi(m[1])    //nolint:errcheck // optional hours group; empty match yields 0
	mins, _ := strconv.Atoi(m[2]) //nolint:errcheck // optional minutes group; empty match yields 0
	return float64(h) + float64(mins)/60.0
}

// parseDurationSeconds distinguishes an absent duration from a measured zero.
func parseDurationSeconds(value string) *int64 {
	groups := durationRE.FindStringSubmatch(value)
	if groups == nil || value == "PT" {
		return nil
	}
	var seconds int64
	for index, unit := range []int64{3600, 60, 1} {
		if groups[index+1] == "" {
			continue
		}
		n, err := strconv.ParseInt(groups[index+1], 10, 64)
		if err != nil || n > (math.MaxInt64-seconds)/unit {
			return nil
		}
		seconds += n * unit
	}
	return &seconds
}
