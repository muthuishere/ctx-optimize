package inv

import (
	"regexp"
	"unicode/utf8"
)

var skuRe = regexp.MustCompile(`^[A-Z]{3}-[0-9]{3}$`)

const maxNameRunes = 40

// validate returns the first failing field, or nil.
func validate(in itemInput) *fieldError {
	if !skuRe.MatchString(in.SKU) {
		return &fieldError{"sku", "must match ^[A-Z]{3}-[0-9]{3}$"}
	}
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > maxNameRunes {
		return &fieldError{"name", "must be 1..40 characters"}
	}
	if in.Qty < 0 {
		return &fieldError{"qty", "must be >= 0"}
	}
	if in.PriceCents < 0 {
		return &fieldError{"price_cents", "must be >= 0"}
	}
	return nil
}
