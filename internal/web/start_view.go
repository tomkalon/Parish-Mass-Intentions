package web

type startView struct {
	ParishName string
	Address    string
	WeekURL    string
	Draft      *draftNotice
	Warning    string
	Version    string
	Update     string
	Notices    int
}

func (v startView) NoticesLabel() string {
	return countOf(v.Notices, "powiadomienie", "powiadomienia", "powiadomień")
}
