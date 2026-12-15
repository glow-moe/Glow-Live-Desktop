package logtail

import (
	"regexp"
	"strconv"
	"time"
)

// unrealStamp is the time an Unreal Engine log line starts with
// ("[2026.12.15-23.08.21:123]", UTC): Fortnite's and TFT's logs.
var unrealStamp = regexp.MustCompile(`^\[(\d{4})\.(\d{2})\.(\d{2})-(\d{2})\.(\d{2})\.(\d{2}):(\d{3})\]`)

// UnrealStamp is an Unreal Engine log line's own time, or zero.
func UnrealStamp(line string) time.Time {
	m := unrealStamp.FindStringSubmatch(line)
	if m == nil {
		return time.Time{}
	}
	n := make([]int, 7)
	for i := range n {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	return time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], n[6]*int(time.Millisecond), time.UTC)
}
