# littlemodel

(The name is a working title.) Small models that check real code, from an
ordinary Go test. You write the rules of a feature as a tiny state machine; the
library walks it and drives the real thing through the same steps. Standard
library only, Go 1.22 or newer, no cgo, no code for one system only.

It checks within a bound, or samples. It does not prove any program correct.

## A first model

```go
func TestDoor(t *testing.T) {
	door := littlemodel.Model[string, string]{
		Init:    []string{"closed"},
		Actions: func(string) []string { return []string{"open", "close", "lock", "unlock"} },
		Step:    func(s, a string) (string, bool) { next, ok := doorRules[s+" "+a]; return next, ok },
	}
	littlemodel.Check(t, door, littlemodel.Func(realDoor), littlemodel.Options{})
}
```

`doorRules` is the model, `realDoor(state, action) (state, error)` is your code:

```go
var doorRules = map[string]string{
	"closed open": "open", "open close": "closed",
	"closed lock": "locked", "locked unlock": "closed",
}
```

A failure shows the shortest way to it:

    the real code differs from the model
      start:  closed
      step 1: lock
              -> locked
      step 2: unlock
              -> closed
      model:  closed
      real:   open
      again:  Options{Replay: "0:2.3"}

## A whole flow

A service driven over HTTP; `Check` compares its state after every step.

```go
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
```

## The real thing

Anything with `Reset(state)`, `Apply(action)` and `Observe() (state, error)`.
`Observe` must change nothing. Ready made:

- `Func`: a function from state and action to state.
- `Program`: another program in any language, one JSON line per request on
  stdin, one per reply on stdout. A dead or silent program is an error, not a hang.
- `HTTP`: the same messages, each one a POST.

Messages: `{"op":"reset","state":S}`, `{"op":"apply","action":A}`,
`{"op":"observe"}`. Replies: `{}`, `{"state":S}` for observe, or
`{"error":"why"}`. S and A are your Go values as JSON. See `testdata/jobs.js`.
For goroutines, make one step start them and wait for them.

## What a result says

| Line starts with | Meaning |
|---|---|
| every state within the bound visited | nothing was left out |
| cut by the bound | some step was not walked; the line says why |
| sampled | random walks, or one replayed path |
| failed | see the path |

## Guards against a test that tests nothing

- A model that takes no step fails.
- `Model.Reached` names situations that must happen; one that never does fails.
- `Breaks(t, model, wrongVersion, options)` fails unless a deliberately wrong
  version is caught. A version that only errors does not count.

## Picking a bound

1. Use the fewest things that can still collide: two users, two files, one
   limit of three. Most ordering bugs need no more.
2. Walk the model alone first (`Explore`, or a nil real thing). It is fast and
   says how big the space is.
3. If it all fits, use no bound. If not, set `Depth` to the longest story you
   care about plus one, and raise it while the test stays quick enough.
4. Conform replays from the start for every step. When a step starts a process,
   keep `Depth` small and add `Walks` for long paths.
5. Too big: `Options{Walks: 1000, Length: 50, Seed: 1}`. A failing walk is
   shortened and printed with a `Replay` line.
6. Name the deep situations in `Reached`, so a bound that is too small fails.

Also: `CanReach` fails when some state can no longer get to a goal. `Key` is for
states that cannot be compared with `==`, or look-alikes to count once.

## Limits

- Only what is in the model and the observed state is checked.
- The real thing's hidden state is assumed to follow from the path: a walk keeps
  one shortest path per state, so a bug that needs a particular longer history
  may be missed. Put that history in the state, or sample.
- Goroutine and process order is not controlled.
- `Step` must not change the state it is given. Copy slices and maps.
- JSON turns an empty list into `[]` or `null`; give `Same` if that matters.
- `CanReach` is only checked by exhaustive walks.
- A program you start through a wrapper (a shell, `npm run`): only the wrapper
  is killed on timeout.

More in [DESIGN.md](DESIGN.md).
