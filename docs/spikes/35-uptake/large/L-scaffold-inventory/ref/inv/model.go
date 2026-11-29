package inv

// Item is a stored inventory record.
type Item struct {
	ID         string `json:"id"`
	SKU        string `json:"sku"`
	Name       string `json:"name"`
	Qty        int    `json:"qty"`
	PriceCents int    `json:"price_cents"`
}

type itemInput struct {
	SKU        string `json:"sku"`
	Name       string `json:"name"`
	Qty        int    `json:"qty"`
	PriceCents int    `json:"price_cents"`
}

type adjustInput struct {
	Delta int `json:"delta"`
}

type listResponse struct {
	Items []Item `json:"items"`
}

func (in itemInput) toItem(id string) Item {
	return Item{ID: id, SKU: in.SKU, Name: in.Name, Qty: in.Qty, PriceCents: in.PriceCents}
}
