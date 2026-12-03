package intentions

import (
	"fmt"
	"time"
	_ "time/tzdata"
)

const (
	MassAtLayout = "2006-01-02 15:04"
	DateLayout   = "2006-01-02"
)

var TimeZone = mustLoadLocation("Europe/Warsaw")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func WeekStart(day time.Time) time.Time {
	day = day.In(TimeZone)

	daysSinceMonday := (int(day.Weekday()) + 6) % 7

	y, m, d := day.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, TimeZone)

	return midnight.AddDate(0, 0, -daysSinceMonday)
}

func NextWeekStart(day time.Time) time.Time {
	return WeekStart(day).AddDate(0, 0, 7)
}

func ParseStoredTime(value string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano, "2006-01-02 15:04:05.999999999"} {
		t, err := time.ParseInLocation(layout, value, TimeZone)
		if err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("unknown time format %q", value)
}
