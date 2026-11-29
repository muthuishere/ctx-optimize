package api

// Invoice is the invoice entity.
type Invoice struct {
	ID          string  `json:"id"`
	Number      string  `json:"number"`
	OrderId     string  `json:"order_id"`
	AmountCents int     `json:"amount_cents"`
	Currency    string  `json:"currency"`
	Paid        bool    `json:"paid"`
	DueDays     *int    `json:"due_days,omitempty"`
	Memo        *string `json:"memo,omitempty"`
}

// decodeInvoice reads the entity from a decoded JSON object, reporting missing and mistyped fields.
func decodeInvoice(m map[string]any) (Invoice, []FieldError) {
	var i Invoice
	var errs []FieldError
	i.Number, _ = getString(m, "number", true, &errs)
	i.OrderId, _ = getString(m, "order_id", true, &errs)
	i.AmountCents, _ = getInt(m, "amount_cents", true, &errs)
	i.Currency, _ = getString(m, "currency", true, &errs)
	i.Paid, _ = getBool(m, "paid", true, &errs)
	if v, ok := getInt(m, "due_days", false, &errs); ok {
		i.DueDays = &v
	}
	if v, ok := getString(m, "memo", false, &errs); ok {
		i.Memo = &v
	}
	return i, errs
}

// Validate checks ranges and enums of a decoded Invoice.
func (i Invoice) Validate() []FieldError {
	var errs []FieldError
	checkRange(&errs, "number", len([]rune(i.Number)), 4, 16, "length")
	checkRange(&errs, "order_id", len([]rune(i.OrderId)), 1, 20, "length")
	checkRange(&errs, "amount_cents", i.AmountCents, 1, 10000000, "value")
	checkEnum(&errs, "currency", i.Currency, []string{"USD", "EUR", "INR"})
	_ = i.Paid
	if i.DueDays != nil {
		checkRange(&errs, "due_days", (*i.DueDays), 0, 365, "value")
	}
	if i.Memo != nil {
		checkRange(&errs, "memo", len([]rune((*i.Memo))), noBound, 200, "length")
	}
	return errs
}
