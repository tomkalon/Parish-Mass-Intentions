package web

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
)

type deleteView struct {
	Action   string
	When     string
	Content  string
	CloseURL string
	Title    string

	IsPlaceholder bool

	Effect    string
	OnlyLabel string
	AllURL    string
	AllLabel  string
	All       *deleteAll

	week string
}

type deleteAll struct {
	Action  string
	Text    string
	Paid    string
	BackURL string
}

func newDeleteView(start time.Time, intention intentions.Intention) deleteView {
	at := intention.MassAt.In(intentions.TimeZone)

	when := dayLabel(at) + ", godz. " + clockLabel(at)
	if intention.IsOutsideParish {
		when += " · poza parafią"
	}
	if intention.IsDeceased {
		when += " · za zmarłych"
	}
	if intention.IsGregorian {
		when += " · msza gregoriańska"
	}
	if intention.IsHidden {
		when += " · ukryta na wydruku"
	}

	return deleteView{
		Action:   "/intentions/" + strconv.Itoa(intention.ID) + "/delete",
		When:     when,
		Content:  intention.Content,
		CloseURL: "/?week=" + start.Format(intentions.DateLayout),
		Title:    "Usunąć intencję?",

		IsPlaceholder: intention.IsPlaceholder,

		week: start.Format(intentions.DateLayout),
	}
}

func (d *deleteView) addSeries(s gregorian.Summary, id int, now time.Time, all bool) bool {
	step := slices.IndexFunc(s.Masses, func(m gregorian.Mass) bool { return m.ID == id }) + 1
	if step == 0 {
		return !all
	}
	d.Title = fmt.Sprintf("Usunąć Mszę gregoriańską %d/30?", step)

	if all {
		if step != 1 || s.Count() < 2 {
			return false
		}
		d.All = newDeleteAll(s, deleteURL(d.week, id))
		return true
	}

	w := s.Without(id, now)
	var effect []string
	switch {
	case s.Count() == 1:
		effect = append(effect, "To jedyna Msza tej serii – seria zniknie z listy gregorianek.")
	case step == 1:
		next := shortDate(w.First())
		effect = append(effect, "Seria zacznie się od "+next+" – obecna 2/30 stanie się 1/30, a numery kolejnych Mszy przesuną się o jeden.")
		if amount := s.Amount(); amount > 0 {
			effect = append(effect, "Ofiara "+amount.String()+" przejdzie na Mszę "+next+".")
		}
		d.OnlyLabel = "Usuń tylko tę Mszę"
		d.AllURL = deleteURL(d.week, id) + "&all=1"
		d.AllLabel = "Usuń całą serię (" + countOf(s.Count(), "Msza", "Msze", "Mszy") + ")…"
	case step == s.Count():
		text := "Seria będzie miała " + countOf(s.Count()-1, "Mszę", "Msze", "Mszy")
		if w.Status == gregorian.StatusActive && !w.NextDay.IsZero() {
			text += " – kolejną dodasz od " + shortDate(w.NextDay)
		}
		effect = append(effect, text+".")
	default:
		if gap, ok := newGap(s, w); ok {
			text := "Powstanie przerwa " + shortDate(gap) + " – seria wydłuży się o jedną Mszę"
			if w.Status == gregorian.StatusActive && !w.End.IsZero() {
				text += " (koniec ok. " + shortDate(w.End) + ")"
			}
			effect = append(effect, text+".")
		} else {
			effect = append(effect, "Numery kolejnych Mszy przesuną się o jeden.")
		}
	}

	if s.Count() > 1 {
		switch {
		case s.Status != gregorian.StatusActive && w.Status == gregorian.StatusActive:
			effect = append(effect, "Seria wróci do „W trakcie” – zabraknie w niej jednej Mszy.")
		case step == 1 && w.Status == gregorian.StatusActive && !w.End.IsZero():
			effect = append(effect, "Koniec serii ok. "+shortDate(w.End)+".")
		}
	}
	d.Effect = strings.Join(effect, " ")

	return true
}

func newGap(before, after gregorian.Summary) (time.Time, bool) {
	for _, gap := range after.Gaps {
		if !slices.ContainsFunc(before.Gaps, gap.Equal) {
			return gap, true
		}
	}

	return time.Time{}, false
}

func newDeleteAll(s gregorian.Summary, backURL string) *deleteAll {
	text := countOf(s.Count(), "Msza", "Msze", "Mszy") + ": " + s.First().Format("2.1") + " – " + s.Last().Format("2.1.2006")
	if s.Done > 0 {
		text += ", w tym " + countOf(s.Done, "już odprawiona", "już odprawione", "już odprawionych")
	}

	all := &deleteAll{
		Action:  "/series/" + strconv.Itoa(s.Series.ID) + "/delete",
		Text:    text + ".",
		BackURL: backURL,
	}
	if amount := s.Amount(); amount > 0 {
		all.Paid = "Ofiara " + amount.String() + " zniknie z wpłat i z księgi intencji."
	}

	return all
}
