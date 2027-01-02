package littlemodel_test

// The two examples in README.md, as tests, so they cannot go stale.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/muthuishere/littlemodel"
)

var doorRules = map[string]string{
	"closed open": "open", "open close": "closed",
	"closed lock": "locked", "locked unlock": "closed",
}

// realDoor stands in for the code under test.
func realDoor(s, a string) (string, error) {
	next, ok := doorRules[s+" "+a]
	if !ok {
		return s, fmt.Errorf("cannot %s a %s door", a, s)
	}
	return next, nil
}

func TestDoor(t *testing.T) {
	door := littlemodel.Model[string, string]{
		Init:    []string{"closed"},
		Actions: func(string) []string { return []string{"open", "close", "lock", "unlock"} },
		Step:    func(s, a string) (string, bool) { next, ok := doorRules[s+" "+a]; return next, ok },
	}
	littlemodel.Check(t, door, littlemodel.Func(realDoor), littlemodel.Options{})
}

// shop stands in for the service under test.
func shop() http.Handler {
	var o order
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Op, Action string
			State      order
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch {
		case q.Op == "reset":
			o = q.State
		case q.Action == "reserve":
			o.Stock, o.Reserved = o.Stock-1, o.Reserved+1
		case q.Action == "cancel":
			o.Stock, o.Reserved = o.Stock+1, o.Reserved-1
		case q.Action == "ship":
			o.Reserved, o.Shipped = o.Reserved-1, o.Shipped+1
		}
		json.NewEncoder(w).Encode(map[string]any{"state": o})
	})
}

type order struct {
	Stock, Reserved, Shipped int
}

func TestShopFlow(t *testing.T) {
	rules := littlemodel.Model[order, string]{
		Init:    []order{{Stock: 3}},
		Actions: func(order) []string { return []string{"reserve", "cancel", "ship"} },
		Step: func(o order, a string) (order, bool) {
			switch {
			case a == "reserve" && o.Stock > 0:
				o.Stock, o.Reserved = o.Stock-1, o.Reserved+1
			case a == "cancel" && o.Reserved > 0:
				o.Stock, o.Reserved = o.Stock+1, o.Reserved-1
			case a == "ship" && o.Reserved > 0:
				o.Reserved, o.Shipped = o.Reserved-1, o.Shipped+1
			default:
				return o, false
			}
			return o, true
		},
		Check: func(_ order, _ string, o order) string {
			if o.Stock+o.Reserved+o.Shipped != 3 {
				return "an item appeared or disappeared"
			}
			return ""
		},
		Reached: map[string]func(order, string, order) bool{
			"sold out": func(_ order, _ string, o order) bool { return o.Shipped == 3 },
		},
	}
	server := httptest.NewServer(shop()) // your service, with a test-only endpoint
	defer server.Close()
	littlemodel.Check(t, rules, &littlemodel.HTTP[order, string]{URL: server.URL}, littlemodel.Options{})
}
