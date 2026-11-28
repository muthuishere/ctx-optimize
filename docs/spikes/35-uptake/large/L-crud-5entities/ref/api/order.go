package api

// Order is the order entity.
type Order struct {
	ID         string  `json:"id"`
	CustomerId string  `json:"customer_id"`
	Status     string  `json:"status"`
	TotalCents int     `json:"total_cents"`
	Items      int     `json:"items"`
	Note       *string `json:"note,omitempty"`
	Gift       *bool   `json:"gift,omitempty"`
}

// decodeOrder reads the entity from a decoded JSON object, reporting missing and mistyped fields.
func decodeOrder(m map[string]any) (Order, []FieldError) {
	var o Order
	var errs []FieldError
	o.CustomerId, _ = getString(m, "customer_id", true, &errs)
	o.Status, _ = getString(m, "status", true, &errs)
	o.TotalCents, _ = getInt(m, "total_cents", true, &errs)
	o.Items, _ = getInt(m, "items", true, &errs)
	if v, ok := getString(m, "note", false, &errs); ok {
		o.Note = &v
	}
	if v, ok := getBool(m, "gift", false, &errs); ok {
		o.Gift = &v
	}
	return o, errs
}

// Validate checks ranges and enums of a decoded Order.
func (o Order) Validate() []FieldError {
	var errs []FieldError
	checkRange(&errs, "customer_id", len([]rune(o.CustomerId)), 1, 20, "length")
	checkEnum(&errs, "status", o.Status, []string{"new", "paid", "shipped", "cancelled"})
	checkRange(&errs, "total_cents", o.TotalCents, 0, 10000000, "value")
	checkRange(&errs, "items", o.Items, 1, 500, "value")
	if o.Note != nil {
		checkRange(&errs, "note", len([]rune((*o.Note))), noBound, 120, "length")
	}
	if o.Gift != nil {
		_ = (*o.Gift)
	}
	return errs
}
