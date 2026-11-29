package api

// Ticket is the ticket entity.
type Ticket struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Severity string  `json:"severity"`
	Reporter string  `json:"reporter"`
	Assignee *string `json:"assignee,omitempty"`
	Points   *int    `json:"points,omitempty"`
	Open     bool    `json:"open"`
}

// decodeTicket reads the entity from a decoded JSON object, reporting missing and mistyped fields.
func decodeTicket(m map[string]any) (Ticket, []FieldError) {
	var t Ticket
	var errs []FieldError
	t.Title, _ = getString(m, "title", true, &errs)
	t.Severity, _ = getString(m, "severity", true, &errs)
	t.Reporter, _ = getString(m, "reporter", true, &errs)
	if v, ok := getString(m, "assignee", false, &errs); ok {
		t.Assignee = &v
	}
	if v, ok := getInt(m, "points", false, &errs); ok {
		t.Points = &v
	}
	t.Open, _ = getBool(m, "open", true, &errs)
	return t, errs
}

// Validate checks ranges and enums of a decoded Ticket.
func (t Ticket) Validate() []FieldError {
	var errs []FieldError
	checkRange(&errs, "title", len([]rune(t.Title)), 3, 100, "length")
	checkEnum(&errs, "severity", t.Severity, []string{"low", "medium", "high", "critical"})
	checkRange(&errs, "reporter", len([]rune(t.Reporter)), 3, 60, "length")
	if t.Assignee != nil {
		checkRange(&errs, "assignee", len([]rune((*t.Assignee))), 3, 60, "length")
	}
	if t.Points != nil {
		checkRange(&errs, "points", (*t.Points), 1, 13, "value")
	}
	_ = t.Open
	return errs
}
