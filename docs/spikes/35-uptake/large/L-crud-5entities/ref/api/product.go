package api

// Product is the product entity.
type Product struct {
	ID         string `json:"id"`
	Sku        string `json:"sku"`
	Title      string `json:"title"`
	PriceCents int    `json:"price_cents"`
	Stock      *int   `json:"stock,omitempty"`
	Category   string `json:"category"`
	Published  *bool  `json:"published,omitempty"`
}

// decodeProduct reads the entity from a decoded JSON object, reporting missing and mistyped fields.
func decodeProduct(m map[string]any) (Product, []FieldError) {
	var p Product
	var errs []FieldError
	p.Sku, _ = getString(m, "sku", true, &errs)
	p.Title, _ = getString(m, "title", true, &errs)
	p.PriceCents, _ = getInt(m, "price_cents", true, &errs)
	if v, ok := getInt(m, "stock", false, &errs); ok {
		p.Stock = &v
	}
	p.Category, _ = getString(m, "category", true, &errs)
	if v, ok := getBool(m, "published", false, &errs); ok {
		p.Published = &v
	}
	return p, errs
}

// Validate checks ranges and enums of a decoded Product.
func (p Product) Validate() []FieldError {
	var errs []FieldError
	checkRange(&errs, "sku", len([]rune(p.Sku)), 3, 12, "length")
	checkRange(&errs, "title", len([]rune(p.Title)), 1, 80, "length")
	checkRange(&errs, "price_cents", p.PriceCents, 1, 1000000, "value")
	if p.Stock != nil {
		checkRange(&errs, "stock", (*p.Stock), 0, 100000, "value")
	}
	checkEnum(&errs, "category", p.Category, []string{"tools", "toys", "books", "food"})
	if p.Published != nil {
		_ = (*p.Published)
	}
	return errs
}
