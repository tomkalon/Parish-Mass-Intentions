package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"go-parafia/internal/database"
	"go-parafia/internal/demo"
	"go-parafia/internal/intentions"
	"go-parafia/internal/masses"
	"go-parafia/internal/settings"
)

const (
	wipePhrase = "PotwierdzamUsuwanieBazyDanych"
	demoPhrase = "PotwierdzamDaneTestowe"
)

func databaseSectionURL(week, param string) string {
	query := url.Values{param: {"1"}}
	if week != "" {
		query.Set("week", week)
	}

	return "/settings?" + query.Encode() + "#baza"
}

func wipeDialog(week, problem string) *settingsDialog {
	return &settingsDialog{
		Title:    "Wyczyścić bazę danych?",
		Text:     "Zostaną usunięte wszystkie intencje i godziny Mszy, gregorianki, listy „Po pogrzebie” z zamówieniami, kosz i święta. Zostaną ustawienia: nazwa i adres parafii, wpłaty, powiadomienia oraz porządki Mszy ze stałymi intencjami.",
		Note:     "Przed czyszczeniem program zapisze kopię obecnych danych (plik .bak w folderze danych, a jeśli jest ustawiony – także w folderze kopii) – z niej można wrócić przez „Importuj dane…”.",
		Action:   "/settings/wipe",
		Button:   "Wyczyść bazę danych",
		Week:     week,
		CloseURL: settingsURL(week, false) + "#baza",
		Phrase:   wipePhrase,
		Error:    problem,
	}
}

func demoDialog(week, problem string) *settingsDialog {
	return &settingsDialog{
		Title:    "Dodać dane testowe?",
		Text:     "Program doda przykładową parafię: godziny Mszy i intencje od 6 tygodni wstecz do 6 tygodni naprzód, trzy gregorianki, pięć list „Po pogrzebie” z zamówieniami i święta. To dane do nauki i pokazu – nie mieszaj ich z prawdziwymi intencjami.",
		Action:   "/settings/demo",
		Button:   "Dodaj dane testowe",
		Week:     week,
		CloseURL: settingsURL(week, false) + "#baza",
		Safe:     true,
		Phrase:   demoPhrase,
		Error:    problem,
	}
}

func (h *handler) backupBefore(label string) (string, error) {
	name := "data-" + h.now().In(intentions.TimeZone).Format("2006-01-02-150405") + "-" + label + ".db.bak"
	err := database.Export(h.db, filepath.Join(h.dataDir, name))
	if err != nil {
		log.Printf("error backing up data %s: %v", label, err)
	}

	return name, err
}

func backupNotice(name string) string {
	return "Przed tą zmianą zapisano kopię danych: " + name + " w folderze danych. Wrócisz do niej przez „Importuj dane…”."
}

func confirmed(r *http.Request, phrase string) bool {
	return strings.TrimSpace(r.PostForm.Get("confirm")) == phrase
}

func (h *handler) wipeData(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}
	week := normalizeWeek(r.PostForm.Get("week"))
	if !confirmed(r, wipePhrase) {
		h.renderSettingsWith(w, http.StatusUnprocessableEntity, week, func(view *settingsView) {
			view.Dialog = wipeDialog(week, "Wpisz dokładnie: "+wipePhrase+" – baza nie została wyczyszczona.")
		})
		return
	}

	name, err := h.backupBefore("przed-czyszczeniem")
	if err != nil {
		log.Printf("error backing up data before clearing: %v", err)
		h.renderSettingsWith(w, http.StatusInternalServerError, week, func(view *settingsView) {
			view.Dialog = wipeDialog(week, "Nie udało się zapisać kopii danych, więc baza nie została wyczyszczona. Spróbuj ponownie albo zajrzyj do dziennika błędów.")
		})
		return
	}

	copied := h.copyToBackupFolder()

	cleared, err := database.ClearRecords(h.db)
	if err != nil {
		log.Printf("error clearing the database: %v", err)
		serverError(w)
		return
	}
	err = h.drafts.Discard()
	if err != nil {
		log.Printf("error discarding the draft after clearing: %v", err)
	}

	query := url.Values{
		"wiped": {name},
		"wi":    {strconv.FormatInt(cleared.Intentions, 10)},
		"ws":    {strconv.FormatInt(cleared.Series, 10)},
		"wd":    {strconv.FormatInt(cleared.Deceased, 10)},
		"wf":    {strconv.FormatInt(cleared.Feasts, 10)},
	}
	if copied != "" {
		query.Set("wc", copied)
	}
	if week != "" {
		query.Set("week", week)
	}
	http.Redirect(w, r, "/settings?"+query.Encode()+"#baza", http.StatusSeeOther)
}

func (h *handler) copyToBackupFolder() string {
	dir := h.backups.State().Dir
	if dir == "" {
		return ""
	}

	copied := "intencje-przed-czyszczeniem-" + h.now().In(intentions.TimeZone).Format("2006-01-02-150405") + ".db"
	err := database.Export(h.db, filepath.Join(dir, copied))
	if err != nil {
		log.Printf("error copying the data to the backup folder before clearing: %v", err)
		return ""
	}

	return copied
}

func wipedNotice(query url.Values) string {
	count := func(name string) int {
		n, _ := strconv.Atoi(query.Get(name))
		return n
	}

	text := fmt.Sprintf("Wyczyszczono bazę danych: usunięto %s (z pustymi godzinami Mszy), %s, %s i %s. Kopia sprzed czyszczenia: %s w folderze danych.",
		countOf(count("wi"), "wpis", "wpisy", "wpisów"),
		countOf(count("ws"), "gregoriankę", "gregorianki", "gregorianek"),
		countOf(count("wd"), "listę „Po pogrzebie”", "listy „Po pogrzebie”", "list „Po pogrzebie”"),
		countOf(count("wf"), "święto", "święta", "świąt"),
		query.Get("wiped"))
	if copied := query.Get("wc"); copied != "" {
		text += " Ta sama kopia jest też w folderze kopii jako " + copied + "."
	}

	return text
}

func (h *handler) seedDemo(w http.ResponseWriter, r *http.Request) {
	err := r.ParseForm()
	if err != nil {
		http.Error(w, "nieprawidłowe dane formularza", http.StatusBadRequest)
		return
	}
	week := normalizeWeek(r.PostForm.Get("week"))
	fail := func(status int, problem string) {
		h.renderSettingsWith(w, status, week, func(view *settingsView) {
			view.Dialog = demoDialog(week, problem)
		})
	}
	if !confirmed(r, demoPhrase) {
		fail(http.StatusUnprocessableEntity, "Wpisz dokładnie: "+demoPhrase+" – nic nie dodano.")
		return
	}

	schedule, ok, err := h.demoSchedule()
	if err != nil {
		log.Printf("error loading schedules for test data: %v", err)
		serverError(w)
		return
	}
	if !ok {
		fail(http.StatusConflict, "Nie ma żadnego porządku Mszy – przywróć domyślne porządki w sekcji „Porządki Mszy”.")
		return
	}

	summary, err := demo.Seed(h.db, h.now(), schedule)
	if errors.Is(err, demo.ErrNotEmpty) {
		fail(http.StatusConflict, "W bazie są już intencje albo listy „Po pogrzebie”. Dane testowe można dodać tylko do pustej bazy – najpierw ją wyczyść.")
		return
	}
	if err != nil {
		log.Printf("error adding test data: %v", err)
		serverError(w)
		return
	}

	query := url.Values{
		"demo_added": {strconv.Itoa(summary.Intentions)},
		"ds":         {strconv.Itoa(summary.Series)},
		"dd":         {strconv.Itoa(summary.Deceased)},
		"df":         {strconv.Itoa(summary.Feasts)},
	}
	if week != "" {
		query.Set("week", week)
	}
	http.Redirect(w, r, "/settings?"+query.Encode()+"#baza", http.StatusSeeOther)
}

func (h *handler) demoSchedule() (masses.Schedule, bool, error) {
	schedules, err := masses.Load(h.db)
	if err != nil || len(schedules) == 0 {
		return masses.Schedule{}, false, err
	}

	setting, err := settings.Load(h.db)
	if err != nil {
		log.Printf("error loading settings: %v", err)
	}
	for _, s := range schedules {
		if s.ID == setting.SelectedScheduleID {
			return s, true, nil
		}
	}

	return schedules[0], true, nil
}

func demoNotice(query url.Values) string {
	count := func(name string) int {
		n, _ := strconv.Atoi(query.Get(name))
		return n
	}

	return fmt.Sprintf("Dodano dane testowe: %s, %s, %s i %s – od 6 tygodni wstecz do 6 tygodni naprzód.",
		countOf(count("demo_added"), "intencję", "intencje", "intencji"),
		countOf(count("ds"), "gregoriankę", "gregorianki", "gregorianek"),
		countOf(count("dd"), "listę „Po pogrzebie”", "listy „Po pogrzebie”", "list „Po pogrzebie”"),
		countOf(count("df"), "święto", "święta", "świąt"))
}
