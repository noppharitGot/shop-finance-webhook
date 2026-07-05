package clock

import "time"

var bangkok = time.FixedZone("Asia/Bangkok", 7*60*60)

func Bangkok() *time.Location {
	return bangkok
}

func Now() time.Time {
	return time.Now().In(bangkok)
}
