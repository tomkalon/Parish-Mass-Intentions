package web

import (
	"net/url"
	"strconv"
	"strings"
)

// planMode is a planning mode of the week view that must survive moving
// around the calendar: placing pool orders (place=…), starting a gregorian
// series from the pool (greg=…, gout=1 outside the parish) or adding a Mass
// for a deceased (mass_for=…).
type planMode struct {
	place    []int
	greg     []int
	outside  bool
	deceased int
}

func parsePlanMode(values url.Values) (planMode, bool) {
	place, ok := positiveInts(values["place"])
	if !ok {
		return planMode{}, false
	}
	greg, ok := positiveInts(values["greg"])
	if !ok {
		return planMode{}, false
	}
	deceased, ok := positiveInts(values["mass_for"])
	if !ok || len(deceased) > 1 {
		return planMode{}, false
	}

	mode := planMode{place: place, greg: greg, outside: len(greg) > 0 && values.Get("gout") == "1"}
	if len(deceased) == 1 {
		mode.deceased = deceased[0]
	}
	kinds := 0
	for _, on := range []bool{len(place) > 0, len(greg) > 0, mode.deceased > 0} {
		if on {
			kinds++
		}
	}
	if kinds > 1 {
		return planMode{}, false
	}

	return mode, true
}

func (m planMode) active() bool {
	return len(m.place) > 0 || len(m.greg) > 0 || m.deceased > 0
}

func (m planMode) query() string {
	var values url.Values
	switch {
	case len(m.place) > 0:
		values = url.Values{"place": idStrings(m.place)}
	case len(m.greg) > 0:
		values = url.Values{"greg": idStrings(m.greg)}
		if m.outside {
			values.Set("gout", "1")
		}
	case m.deceased > 0:
		values = url.Values{"mass_for": {strconv.Itoa(m.deceased)}}
	default:
		return ""
	}

	return "&" + values.Encode()
}

func (m planMode) Fields() []previewField {
	var fields []previewField
	for _, id := range m.place {
		fields = append(fields, previewField{Name: "place", Value: strconv.Itoa(id)})
	}
	for _, id := range m.greg {
		fields = append(fields, previewField{Name: "greg", Value: strconv.Itoa(id)})
	}
	if m.outside {
		fields = append(fields, previewField{Name: "gout", Value: "1"})
	}
	if m.deceased > 0 {
		fields = append(fields, previewField{Name: "mass_for", Value: strconv.Itoa(m.deceased)})
	}

	return fields
}

func idStrings(ids []int) []string {
	list := make([]string, 0, len(ids))
	for _, id := range ids {
		list = append(list, strconv.Itoa(id))
	}

	return list
}

func keepMode(target string, form url.Values) string {
	mode, ok := parsePlanMode(form)
	if !ok {
		return target
	}

	return withMode(target, mode)
}

func withMode(target string, mode planMode) string {
	if !mode.active() {
		return target
	}

	target, fragment, found := strings.Cut(target, "#")
	if found {
		fragment = "#" + fragment
	}

	return target + mode.query() + fragment
}

func keepModeInWeek(view *weekView, mode planMode) {
	if !mode.active() {
		return
	}

	for i := range view.Days {
		for j := range view.Days[i].Masses {
			mass := &view.Days[i].Masses[j]
			for _, list := range [][]intentionView{mass.Parish, mass.Outside} {
				for k := range list {
					list[k].EditURL = withMode(list[k].EditURL, mode)
					list[k].DeleteURL = withMode(list[k].DeleteURL, mode)
				}
			}
		}
	}
	if view.Form != nil {
		view.Form.CloseURL = withMode(view.Form.CloseURL, mode)
		view.Form.Mode = mode
	}
	if view.Delete != nil {
		view.Delete.CloseURL = withMode(view.Delete.CloseURL, mode)
		view.Delete.AllURL = withMode(view.Delete.AllURL, mode)
		if view.Delete.All != nil {
			view.Delete.All.BackURL = withMode(view.Delete.All.BackURL, mode)
		}
	}
}
