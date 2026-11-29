# Inventory service spec

Build an in-memory HTTP inventory service as Go package `inv` in directory `inv/` (import path `fx/inv`; module `fx`, go 1.22, so `http.ServeMux` method patterns such as `"GET /items/{id}"` are available). Standard library only.

## Public API (the only symbols the acceptance test uses)

```go
type Config struct{ MaxItems int } // MaxItems <= 0 means unlimited
func NewServer(cfg Config) http.Handler
```

Each `NewServer` call returns an independent server with its own empty store. It must be safe for concurrent use.

## Item JSON

`{"id": "<non-empty string, unique, assigned by server>", "sku": "ABC-123", "name": "Widget", "qty": 5, "price_cents": 250}`

## Endpoints

All JSON responses carry `Content-Type: application/json`. Every error response (400/403/404/409/422) has body `{"error": "<message>"}`; 422 also has `"field"` naming the offending JSON field (`sku`, `name`, `qty` or `price_cents`).

| Method and path | Behaviour |
|---|---|
| `GET /healthz` | 200 `{"status":"ok"}` |
| `POST /items` | body `{sku,name,qty,price_cents}`. 201 with the created Item. Missing numeric fields default to 0. |
| `GET /items` | 200 `{"items":[Item,...]}` sorted ascending by `sku` (always a JSON array, `[]` when empty). Optional `min_qty=N` keeps items with qty >= N; optional `limit=N` keeps the first N after filtering. `min_qty` must be an integer >= 0 and `limit` an integer >= 1, otherwise 400. |
| `GET /items/{id}` | 200 Item; 404 if unknown |
| `PUT /items/{id}` | full replace with body `{sku,name,qty,price_cents}`; id is unchanged; 200 with the updated Item; 404 if unknown; same validation as POST; a sku already used by a *different* item is 409 (keeping the item's own sku is fine) |
| `DELETE /items/{id}` | 204 with empty body; 404 if unknown |
| `POST /items/{id}/adjust` | body `{"delta": N}` (integer, may be negative). Adds delta to qty. 200 with the updated Item. If the result would be negative: 409 and qty is unchanged. 404 if unknown. |

## Validation (POST and PUT)

Check in this order, report the FIRST failure as 422 with its `field`:
1. `sku` must match `^[A-Z]{3}-[0-9]{3}$`
2. `name` must be 1..40 characters (count runes)
3. `qty` >= 0
4. `price_cents` >= 0

A body that is not valid JSON (or has a wrongly typed field) is 400, checked before validation.

## Conflict and limit order (POST)

After validation passes: a sku that already exists -> 409; otherwise, if the store already holds `MaxItems` items (MaxItems > 0) -> 403. (PUT and adjust never create items, so the limit does not apply to them.) Deleting an item frees a slot.

## Middleware

Every response (including errors and 404s) carries an `X-Request-ID` header: echo the request's `X-Request-ID` if it sent a non-empty one, otherwise generate a non-empty unique value.

## Layout and quality bar

- Scaffold it properly: at least 8 non-test `.go` files in `inv/` (for example `config.go errors.go model.go store.go validate.go handlers.go middleware.go server.go`).
- Write your own tests in `inv/` (not named `accept_test.go`), at least 150 lines.
- Run `gofmt -l .`, `go vet ./...` and `go test ./...` yourself until clean.
