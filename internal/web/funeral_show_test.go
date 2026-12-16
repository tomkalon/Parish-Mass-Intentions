package web

import (
	"regexp"
	"strconv"
	"testing"
)

func TestFuneralCardHasAShowButton(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowalski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)

	closed := getFunerals(t, h, "/funerals?week=2026-12-07").Body.String()
	toggle := findHref(t, closed, `<a class="funeral-summary" href="([^"]+)"`)
	show := findHref(t, closed, `<a class="button button-compact button-show" href="([^"]+)" aria-expanded="false" aria-label="Pokaż: &#43; Jan Kowalski">`)
	if show != toggle || toggle != "/funerals?week=2026-12-07&deceased="+id+"#z-"+id {
		t.Errorf("„Pokaż” opens %q, the card opens %q; want both to open the card", show, toggle)
	}
	if !regexp.MustCompile(`aria-label="Pokaż: &#43; Jan Kowalski">.*</svg>Pokaż</a>`).MatchString(closed) {
		t.Error("the button has no „Pokaż” label")
	}

	open := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	hide := findHref(t, open, `<a class="button button-compact button-show" href="([^"]+)" aria-expanded="true" aria-label="Zwiń: &#43; Jan Kowalski">`)
	if hide != findHref(t, open, `<a class="funeral-summary" href="([^"]+)"`) || hide != "/funerals?week=2026-12-07" {
		t.Errorf("„Zwiń” goes to %q, want the closed list", hide)
	}
	checkBody(t, open, `</svg>Zwiń</a>`)
}

func TestSeriesCardHasAShowButton(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	series := seedSeries(t, h.db, "+ Anna Nowak", "2026-12-01 18:00", 3, 150000)
	id := strconv.Itoa(series.ID)

	closed := getPage(t, h, "/series?week=2026-12-07").Body.String()
	show := findHref(t, closed, `<a class="button button-compact button-show" href="([^"]+)" aria-expanded="false" aria-label="Pokaż dni serii: &#43; Anna Nowak">`)
	if toggle := findHref(t, closed, `<a class="series-summary" href="([^"]+)"`); show != toggle || !regexp.MustCompile(`&series=`+id+`$`).MatchString(show) {
		t.Errorf("„Pokaż” opens %q, the card opens %q; want both to open the series", show, toggle)
	}

	open := getPage(t, h, show).Body.String()
	checkBody(t, open, `<div class="series-days">`, `aria-expanded="true" aria-label="Zwiń: &#43; Anna Nowak">`, `</svg>Zwiń</a>`)
}
