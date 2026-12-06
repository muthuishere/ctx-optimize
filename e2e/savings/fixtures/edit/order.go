package edit

import "fmt"

// OrderRef builds a reference for an order of a customer.
func OrderRef(customer string, n int) string {
	return fmt.Sprintf("%s#%d", Normalize(customer), n)
}

// OrderLabel is the display label of an order.
func OrderLabel(customer, item string) string {
	return Normalize(customer) + " / " + Normalize(item)
}
