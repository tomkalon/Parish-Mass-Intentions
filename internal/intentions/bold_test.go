package intentions

import "testing"

func TestBoldRanges(t *testing.T) {
	tests := []struct {
		content, ranges, want string
	}{
		{"+ Jan Kowalski", "2-5", "2-5"},
		{"+ Łucja i Żaneta", "2-7,10-16", "2-7,10-16"},
		{"+ Jan Kowalski", "2-5,5-9", "2-9"},
		{"+ Jan", "2-500", "2-5"},
		{"a\r\nJan", "2-5", "2-5"},
		{"+ Jan", "", ""},
		{"+ Jan", "x-3,4,-1-2,5-2", ""},
	}
	for _, tt := range tests {
		i := Intention{Content: tt.content}
		i.SetBold(ParseBold(tt.content, tt.ranges))
		if got := i.BoldRanges(); got != tt.want {
			t.Errorf("%q with %q = %q, want %q", tt.content, tt.ranges, got, tt.want)
		}
	}
}

func TestBoldIsDroppedWhenContentChangesWithoutIt(t *testing.T) {
	i := Intention{Content: "+ Jan, od Anny"}
	i.SetBold(ParseBold(i.Content, "2-5"))
	i.Content = "+ Ewa, od Jana"
	if i.BoldRunes() != nil || i.BoldRanges() != "" {
		t.Errorf("bold of the old content was kept: %q", i.BoldRanges())
	}
}

func TestTrimBold(t *testing.T) {
	content, flags := TrimBold("  + Jan \n", ParseBold("  + Jan \n", "4-7"))
	if content != "+ Jan" || FormatBold(content, flags) != "2-5" {
		t.Errorf("trimmed %q with %q", content, FormatBold(content, flags))
	}
}
