package web

import (
	"fmt"
	"log"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"go-parafia/internal/intentions"
)

const fromSearch = "search"

type searchMemory struct {
	mu         sync.Mutex
	query      url.Values
	returnWeek string
}

func (m *searchMemory) remember(q searchQuery) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.query = q.values()
	m.returnWeek = ""
}

func (m *searchMemory) openWeek(week string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.returnWeek = week
}

func (m *searchMemory) returnURL(week string) (string, bool) {
	m.mu.Lock()
	returning := m.returnWeek != "" && m.returnWeek == week
	if !returning {
		m.returnWeek = ""
	}
	m.mu.Unlock()

	if !returning {
		return "", false
	}

	target, _ := m.url(week)

	return target, true
}

func (m *searchMemory) url(week string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.query == nil {
		return "/search?week=" + week, false
	}
	query := maps.Clone(m.query)
	query.Set("week", week)

	return "/search?" + query.Encode(), true
}

func searchMassURL(week, date, massTime string) string {
	return newIntentionURL(week, date, massTime) + "&from=" + fromSearch
}

func (h *handler) openedFromSearch(f *formView) {
	f.FromSearch = true
	f.CloseURL, _ = h.searches.url(f.Week)
}

type searchReturn struct {
	URL     string
	Title   string
	Label   string
	Discard bool
}

func (h *handler) returnToSearch(week string, form *formView) *searchReturn {
	target, returning := h.searches.returnURL(week)
	switch {
	case form != nil && form.FromSearch:
		return &searchReturn{URL: form.CloseURL, Title: "Wróć do wyników wyszukiwania bez zapisywania", Label: "Wróć do wyszukiwania", Discard: true}
	case form != nil && form.FromList != nil:
		return &searchReturn{URL: form.CloseURL, Title: form.FromList.ReturnLabel() + " bez zapisywania", Label: form.FromList.ReturnLabel(), Discard: true}
	case returning:
		return &searchReturn{URL: target, Title: "Wróć do wyników wyszukiwania", Label: "Wróć do wyszukiwania"}
	default:
		return nil
	}
}

func (h *handler) backToSearchURL(week string, saved int) string {
	searchURL, _ := h.searches.url(week)

	return searchURL + "&saved=" + strconv.Itoa(saved)
}

type searchSaved struct {
	Label   string
	WeekURL string
	Empty   bool
}

func (h *handler) searchSaved(param string) *searchSaved {
	id, err := strconv.Atoi(param)
	if err != nil || id <= 0 {
		return nil
	}

	found, err := intentions.ByIDs(h.db, []int{id})
	if err != nil {
		log.Printf("error loading saved intention %d: %v", id, err)
		return nil
	}
	intention, ok := found[id]
	if !ok {
		return nil
	}

	at := intention.MassAt.In(intentions.TimeZone)
	week := intentions.WeekStart(at).Format(intentions.DateLayout)

	return &searchSaved{
		Label:   strings.ToLower(weekdayNames[at.Weekday()]) + " " + at.Format("2.1.2006") + ", godz. " + clockLabel(at),
		WeekURL: fmt.Sprintf("/?week=%s&saved=%d&from=%s#i-%d", week, intention.ID, fromSearch, intention.ID),
		Empty:   intention.IsPlaceholder,
	}
}
