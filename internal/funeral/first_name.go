package funeral

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
)

func Names(db *gorm.DB) (map[int]string, error) {
	var list []Deceased
	err := db.Select("id", "name").Find(&list).Error
	names := make(map[int]string, len(list))
	for _, d := range list {
		names[d.ID] = d.Name
	}

	return names, err
}

// BoldFirstName tells which runes of content are the first name of the deceased.
// It needs the whole name in the content, so that nobody else is taken for them.
func BoldFirstName(content, name string) []bool {
	name = strings.TrimSpace(name)
	at := findName(content, name)
	if at < 0 {
		return nil
	}

	flags := make([]bool, utf8.RuneCountInString(content))
	offset := utf8.RuneCountInString(content[:at])
	words := nameWords(name)
	wanted := true
	for _, w := range words {
		text := string([]rune(name)[w.start:w.end])
		switch {
		case text == "i" || text == "oraz":
			wanted = true
		case wanted && isFirstName(text):
			length := utf8.RuneCountInString(strings.TrimRight(text, ",;"))
			for n := range length {
				flags[offset+w.start+n] = true
			}
			wanted = false
		}
	}

	return flags
}

func isFirstName(word string) bool {
	first, _ := utf8.DecodeRuneInString(word)

	return unicode.IsUpper(first) && !strings.HasSuffix(word, ".")
}

func findName(text, name string) int {
	if name == "" {
		return -1
	}
	before := ' '
	for i, r := range text {
		if !isNameRune(before) && startsWithName(text[i:], name) {
			return i
		}
		before = r
	}

	return -1
}

type nameWord struct {
	start, end int
}

func nameWords(text string) []nameWord {
	var words []nameWord
	start := -1
	runes := []rune(text)
	for i, r := range runes {
		switch {
		case unicode.IsSpace(r) && start >= 0:
			words = append(words, nameWord{start, i})
			start = -1
		case !unicode.IsSpace(r) && start < 0:
			start = i
		}
	}
	if start >= 0 {
		words = append(words, nameWord{start, len(runes)})
	}

	return words
}

// renamedBold carries the bold words of an old name over to the new one.
func renamedBold(old, name string, flags []bool) []bool {
	result := make([]bool, utf8.RuneCountInString(name))
	from, to := nameWords(old), nameWords(name)
	if len(from) == 0 {
		return result
	}
	for i, w := range to {
		source := min(i, len(from)-1)
		if len(from) != len(to) {
			source = 0
			if i > 0 && i == len(to)-1 {
				source = len(from) - 1
			}
		}
		if !slices.Contains(flags[from[source].start:from[source].end], true) {
			continue
		}
		start := w.start
		if i > 0 && result[to[i-1].end-1] {
			start = to[i-1].end
		}
		for n := start; n < w.end; n++ {
			result[n] = true
		}
	}

	return result
}
