package web

import (
	"maps"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"go-parafia/internal/intentions"
)

const editUndoTime = 15 * time.Minute

type editMemory struct {
	mu    sync.Mutex
	edits map[int]editEntry
}

type editEntry struct {
	before url.Values
	after  url.Values
	at     time.Time
}

type editUndoView struct {
	Text   string
	Action string
	Fields []previewField
}

func (m *editMemory) remember(id int, before, after url.Values) {
	if equalValues(before, after) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.edits == nil {
		m.edits = make(map[int]editEntry)
	}
	for key, edit := range m.edits {
		if time.Since(edit.at) > editUndoTime {
			delete(m.edits, key)
		}
	}
	m.edits[id] = editEntry{before: before, after: after, at: time.Now()}
}

func (m *editMemory) lookup(id int, current url.Values) (url.Values, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	edit, ok := m.edits[id]
	if !ok || time.Since(edit.at) > editUndoTime || !equalValues(edit.after, current) {
		return nil, false
	}

	return edit.before, true
}

func intentionValues(i intentions.Intention) url.Values {
	at := i.MassAt.In(intentions.TimeZone)
	values := url.Values{
		"day":        {at.Format(intentions.DateLayout)},
		"time":       {at.Format("15:04")},
		"content":    {i.Content},
		"amount":     {i.Amount.FormValue()},
		"accepted":   {i.AcceptedOn},
		"ordered_by": {i.OrderedBy},
		"bold":       {i.BoldRanges()},
	}
	for name, on := range map[string]bool{"outside": i.IsOutsideParish, "gregorian": i.IsGregorian, "deceased": i.IsDeceased, "hidden": i.IsHidden, "funeral": i.DeceasedID > 0} {
		if on {
			values.Set(name, "on")
		}
	}
	if i.FromFixed() {
		values.Set("from_fixed", "1")
	}
	if i.FixedReplaced() {
		values.Set("fixed_replaced", "on")
	}
	if i.DeceasedID > 0 {
		values.Set("deceased_id", strconv.Itoa(i.DeceasedID))
	}

	return values
}

func equalValues(a, b url.Values) bool {
	return maps.EqualFunc(a, b, slices.Equal)
}

func (h *handler) editUndo(id int, mode planMode) *editUndoView {
	if id <= 0 {
		return nil
	}
	var current intentions.Intention
	if err := h.db.Limit(1).Find(&current, id).Error; err != nil || current.ID == 0 {
		return nil
	}
	before, ok := h.edits.lookup(id, intentionValues(current))
	if !ok {
		return nil
	}

	view := &editUndoView{
		Text:   "Zapisano zmiany w intencji „" + shorten(current.Content, 60) + "”.",
		Action: "/intentions/" + strconv.Itoa(id),
		Fields: mode.Fields(),
	}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		for _, value := range before[name] {
			view.Fields = append(view.Fields, previewField{Name: name, Value: value})
		}
	}

	return view
}
