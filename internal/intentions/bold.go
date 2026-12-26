package intentions

import (
	"fmt"
	"hash/crc32"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// ParseBold reads ranges such as "2-5,8-12" and tells which runes of content
// they cover. Carriage returns are not counted, as browsers skip them.
func ParseBold(content, ranges string) []bool {
	var flags []bool
	runes := []rune(content)
	for part := range strings.SplitSeq(ranges, ",") {
		from, to, _ := strings.Cut(part, "-")
		start, err := strconv.Atoi(from)
		if err != nil {
			continue
		}
		end, err := strconv.Atoi(to)
		if err != nil {
			continue
		}

		position := 0
		for i, r := range runes {
			if r == '\r' {
				continue
			}
			if position >= start && position < end {
				if flags == nil {
					flags = make([]bool, len(runes))
				}
				flags[i] = true
			}
			position++
		}
	}

	return flags
}

func FormatBold(content string, flags []bool) string {
	if !slices.Contains(flags, true) {
		return ""
	}

	var ranges []string
	start, position := -1, 0
	for i, r := range []rune(content) {
		if r == '\r' {
			continue
		}
		bold := i < len(flags) && flags[i]
		switch {
		case bold && start < 0:
			start = position
		case !bold && start >= 0:
			ranges = append(ranges, fmt.Sprintf("%d-%d", start, position))
			start = -1
		}
		position++
	}
	if start >= 0 {
		ranges = append(ranges, fmt.Sprintf("%d-%d", start, position))
	}

	return strings.Join(ranges, ",")
}

// TrimBold trims content like strings.TrimSpace and keeps flags in step with it.
func TrimBold(content string, flags []bool) (string, []bool) {
	left := len([]rune(content)) - len([]rune(strings.TrimLeftFunc(content, unicode.IsSpace)))
	content = strings.TrimSpace(content)
	if len(flags) == 0 {
		return content, nil
	}

	return content, flags[left : left+len([]rune(content))]
}

// SetBold stores the bold runes with a checksum of the content, so that they are
// dropped when the content is later changed without them.
func (i *Intention) SetBold(flags []bool) {
	i.Bold = FormatBold(i.Content, flags)
	if i.Bold != "" {
		i.Bold += "#" + checksum(i.Content)
	}
}

func (i Intention) BoldRunes() []bool {
	ranges, sum, _ := strings.Cut(i.Bold, "#")
	if ranges == "" || sum != checksum(i.Content) {
		return nil
	}

	return ParseBold(i.Content, ranges)
}

func (i Intention) BoldRanges() string {
	return FormatBold(i.Content, i.BoldRunes())
}

func checksum(content string) string {
	return fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(content)))
}
