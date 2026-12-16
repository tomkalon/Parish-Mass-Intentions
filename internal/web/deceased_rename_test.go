package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/gregorian"
	"go-parafia/internal/intentions"
)

func TestFixingANameAlsoFixesPlannedMasses(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan := seedDeceased(t, h, "Jan Kowlaski", "2026-11-28", "", funeralNow)
	id := strconv.Itoa(jan.ID)
	single := seedFuneralMass(t, h, jan, "2026-12-08 18:00", "od rodziny", 0)
	orders := seedPool(t, h, jan, funeral.Order{OrderedBy: "od sąsiadów"})
	seedPlaceholder(t, h.db, "2026-12-09 18:00")
	if rec := postStart(t, h, jan, startForm("2026-12-09", "18:00", false, orders[0])); rec.Code != http.StatusSeeOther {
		t.Fatalf("gregorian: %d", rec.Code)
	}
	anna := seedDeceased(t, h, "Anna Kowlaski", "2026-11-29", "", funeralNow)
	annaMass := seedFuneralMass(t, h, anna, "2026-12-10 18:00", "od córki", 0)
	empty := seedDeceased(t, h, "Józef Biel", "2026-11-30", "", funeralNow)

	editForm := func(d funeral.Deceased) string {
		return getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+strconv.Itoa(d.ID)+"&form=edit").Body.String()
	}
	checkBody(t, editForm(jan), `<input type="checkbox" name="rename_masses" value="1" checked> Popraw imię i nazwisko także w treści 2 zapisanych Mszy (np. „+ Jan Kowlaski”), łącznie z gregoriankami</label>`)
	if strings.Contains(editForm(empty), `name="rename_masses"`) {
		t.Error("the box is offered for a deceased without Masses")
	}

	save := func(values url.Values) {
		t.Helper()
		values.Set("week", "2026-12-07")
		values.Set("died", "2026-11-28")
		if rec := postRoute(t, "/funerals/{id}", "/funerals/"+id, h.saveDeceased, values); rec.Code != http.StatusSeeOther {
			t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
		}
	}

	save(url.Values{"name": {"Jan Kowalsky"}})
	if got := loadIntentionByID(t, h.db, single.ID).Content; got != "+ Jan Kowlaski" {
		t.Errorf("without the box the Mass changed to %q", got)
	}
	if d, _ := funeral.Find(h.db, jan.ID); d.Name != "Jan Kowalsky" {
		t.Fatalf("card name = %q", d.Name)
	}

	if err := funeral.Update(h.db, funeral.Deceased{ID: jan.ID, Name: "Jan Kowlaski", DiedOn: "2026-11-28"}); err != nil {
		t.Fatal(err)
	}
	save(url.Values{"name": {"Jan Kowalski"}, "rename_masses": {"1"}})

	if got := loadIntentionByID(t, h.db, single.ID).Content; got != "+ Jan Kowalski" {
		t.Errorf("single Mass = %q, want the fixed name", got)
	}
	var series []intentions.Intention
	h.db.Where("series_id > 0").Find(&series)
	if len(series) != 1 || series[0].Content != "+ Jan Kowalski" {
		t.Fatalf("gregorian Mass = %+v", series)
	}
	if s, _ := gregorian.Load(h.db, series[0].SeriesID, funeralNow); s.Series.Content != "+ Jan Kowalski" {
		t.Errorf("series name = %q", s.Series.Content)
	}
	if got := loadIntentionByID(t, h.db, annaMass.ID).Content; got != "+ Anna Kowlaski" {
		t.Errorf("another deceased's Mass changed to %q", got)
	}
	if strings.Contains(editForm(jan), `name="rename_masses" value="1" checked> Popraw imię i nazwisko także w treści 2 zapisanych Mszy (np. „+ Jan Kowlaski”)`) {
		t.Error("the old spelling is still offered for fixing")
	}

	bad := postRoute(t, "/funerals/{id}", "/funerals/"+id, h.saveDeceased, url.Values{"week": {"2026-12-07"}, "name": {""}, "died": {"2026-11-28"}})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty name: %d", bad.Code)
	}
	checkBody(t, bad.Body.String(), `<input type="checkbox" name="rename_masses" value="1"> Popraw`)
}
