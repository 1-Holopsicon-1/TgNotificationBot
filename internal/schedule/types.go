package schedule

import "strings"

// Auditory is a classroom entry attached to a lesson. Title may contain HTML.
type Auditory struct {
	Title string `json:"title"`
	Color string `json:"color"`
}

// Lesson is a single lesson slot from the dmami grid.
type Lesson struct {
	Dts        string     `json:"dts"`
	Df         string     `json:"df"`
	Dt         string     `json:"dt"`
	Sbj        string     `json:"sbj"`
	Teacher    string     `json:"teacher"`
	Teachers   []string   `json:"teachers"`
	Auditories []Auditory `json:"auditories"`
	ShortRooms []string   `json:"shortRooms"`
	Location   string     `json:"location"`
	Type       string     `json:"type"`
	ELink      *string    `json:"e_link"`
}

// Link returns the lesson's join URL and whether one is present. A non-empty
// ELink takes priority; otherwise the first non-empty href found in the
// auditories' titles (in array order) is used. Empty href values are skipped.
func (l Lesson) Link() (url string, has bool) {
	if l.ELink != nil && *l.ELink != "" {
		return *l.ELink, true
	}
	for _, a := range l.Auditories {
		if u, ok := hrefFromTitle(a.Title); ok {
			return u, true
		}
	}
	return "", false
}

// hrefFromTitle extracts the first non-empty href attribute value from an
// HTML title. Both double and single quotes are supported; an unclosed quote
// or an empty value yields no URL.
func hrefFromTitle(title string) (string, bool) {
	for {
		di := strings.Index(title, `href="`)
		si := strings.Index(title, `href='`)
		if di < 0 && si < 0 {
			return "", false
		}
		idx, quote := di, byte('"')
		if di < 0 || (si >= 0 && si < di) {
			idx, quote = si, byte('\'')
		}
		rest := title[idx+len(`href=`)+1:]
		end := strings.IndexByte(rest, quote)
		if end < 0 {
			return "", false
		}
		u := rest[:end]
		if u != "" {
			return u, true
		}
		title = rest[end+1:]
	}
}

// GroupInfo describes the group a dmami response was built for.
type GroupInfo struct {
	Title    string  `json:"title"`
	Course   int     `json:"course"`
	DateFrom string  `json:"dateFrom"`
	DateTo   string  `json:"dateTo"`
	Evening  int     `json:"evening"`
	Comment  *string `json:"comment"`
}

// Response is one dmami schedule payload (semester or session).
type Response struct {
	Status    string                         `json:"status"`
	Grid      map[string]map[string][]Lesson `json:"grid"`
	Group     GroupInfo                      `json:"group"`
	IsSession bool                           `json:"isSession"`
}

// Schedule holds both dmami payloads parsed for a single group.
type Schedule struct {
	Sem, Ses Response
}
