package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"go-parafia/internal/funeral"
	"go-parafia/internal/intentions"
)

func TestPlanAMassHandedOverOutsideTheParish(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	id := strconv.Itoa(jan.ID)
	handed := orders[1]
	if err := funeral.HandOver(h.db, jan.ID, []int{handed.ID}, "o. Paweł, franciszkanie w Krakowie", "2026-12-02"); err != nil {
		t.Fatal(err)
	}
	seedIntention(t, h.db, "2026-12-08 07:00", false, "Za parafian")
	path := "/funerals/" + id + "/orders/" + strconv.Itoa(handed.ID)

	list := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id).Body.String()
	checkBody(t, list, `<a class="link-action" href="/funerals?week=2026-12-07&amp;deceased=`+id+`&amp;planhanded=`+strconv.Itoa(handed.ID)+`#z-`+id+`" aria-label="Zaplanuj termin: od sąsiadów">Zaplanuj</a>`)

	form := getFunerals(t, h, "/funerals?week=2026-12-07&deceased="+id+"&planhanded="+strconv.Itoa(handed.ID)).Body.String()
	checkBody(t, form,
		`<form class="hand-form handed-plan" method="post" action="`+path+`/place">`,
		`<p class="hand-title">Termin Mszy poza parafią: od sąsiadów</p>`,
		`Przekazana: o. Paweł, franciszkanie w Krakowie.`,
		`<option value="18:00" selected>18:00</option>`,
	)

	rec := postRoute(t, "/funerals/{id}/orders/{order}/place", path+"/place", h.placeOrder, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"07:00"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("planning on a busy parish Mass: %d %s", rec.Code, rec.Body.String())
	}
	o, _ := funeral.FindOrder(h.db, jan.ID, handed.ID)
	if o.IntentionID == 0 || o.HandedTo == "" {
		t.Fatalf("order after planning = %+v", o)
	}
	mass := loadIntentionByID(t, h.db, o.IntentionID)
	if !mass.IsOutsideParish || mass.DeceasedID != jan.ID || mass.OrderedBy != "od sąsiadów" || mass.Amount != 50000 || mass.Content != "+ Jan Kowalski" {
		t.Errorf("planned Mass = %+v", mass)
	}

	after := getFunerals(t, h, strings.Split(rec.Header().Get("Location"), "#")[0]).Body.String()
	checkBody(t, after,
		`Zaplanowano „od sąsiadów” poza parafią na wt 8.12.2026, godz. 7:00.`,
		`<span class="badge badge-outside">poza parafią</span> <span class="mass-handed">przekazana: o. Paweł, franciszkanie w Krakowie</span>`,
	)
	if strings.Contains(after, "planhanded=") {
		t.Error("the planned order is still in „Przekazane poza parafię”")
	}

	deleted := postRoute(t, "/intentions/{id}/delete", "/intentions/"+strconv.Itoa(mass.ID)+"/delete", h.delete, url.Values{})
	if deleted.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", deleted.Code)
	}
	if o, _ := funeral.FindOrder(h.db, jan.ID, handed.ID); !o.Handed() || o.HandedTo != "o. Paweł, franciszkanie w Krakowie" {
		t.Fatalf("after deleting the Mass the order = %+v, want handed again", o)
	}

	batch := strings.TrimPrefix(deleted.Header().Get("Location"), "/?week=2026-12-07&deleted=")
	restored := postRoute(t, "/trash/{batch}/restore", "/trash/"+batch+"/restore", h.restoreTrash, url.Values{})
	if restored.Code != http.StatusSeeOther {
		t.Fatalf("undo: %d %s", restored.Code, restored.Body.String())
	}
	if o, _ := funeral.FindOrder(h.db, jan.ID, handed.ID); o.IntentionID == 0 {
		t.Errorf("„Cofnij” did not plan the handed order again: %+v", o)
	}

	var count int64
	h.db.Model(&intentions.Intention{}).Where("is_outside_parish = ?", true).Count(&count)
	if count != 1 {
		t.Errorf("outside Masses = %d, want 1", count)
	}
}

func TestPlanningAPoolOrderStillChecksTheMass(t *testing.T) {
	h := newTestHandler(t, funeralNow)
	jan, orders := composePool(t, h)
	path := "/funerals/" + strconv.Itoa(jan.ID) + "/orders/" + strconv.Itoa(orders[0].ID) + "/place"
	gregorian := newIntention(t, 0, "2026-12-08 18:00", false, "+ Józef")
	gregorian.IsGregorian = true
	if err := h.db.Create(&gregorian).Error; err != nil {
		t.Fatal(err)
	}

	rec := postRoute(t, "/funerals/{id}/orders/{order}/place", path, h.placeOrder, url.Values{"week": {"2026-12-07"}, "day": {"2026-12-08"}, "time": {"18:00"}})
	if rec.Code != http.StatusConflict {
		t.Errorf("pool order on a gregorian Mass: %d, want 409", rec.Code)
	}
}
