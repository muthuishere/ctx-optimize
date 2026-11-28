# In-memory CRUD API for five entities

`schema.json` describes five entities (user, product, order, invoice, ticket). Each has a `name`,
a `plural` (route segment) and `fields`: `name`, `type` (`string`|`int`|`bool`), `required`,
optional `min`/`max` (string: length in characters; int: value, both inclusive), optional `enum`
(allowed string values), an `example` valid value, and `bad`: a list of invalid values for that field.

## Package `api` (directory `api/`, import path `fx/api`)

`func NewAPI() http.Handler` returns a fresh handler with empty in-memory stores. For every entity,
with `<plural>` from the schema (`users`, `products`, `orders`, `invoices`, `tickets`):

| route | success | notes |
|---|---|---|
| `POST /<plural>` | 201 + the stored object | assigns the next id |
| `GET /<plural>` | 200 + JSON array, creation order, `[]` when empty (never `null`) | |
| `GET /<plural>/{id}` | 200 + object | 404 if unknown |
| `PUT /<plural>/{id}` | 200 + object | replaces the whole object (optional fields not sent are gone); 404 if unknown; validated like POST |
| `DELETE /<plural>/{id}` | 204, empty body | 404 if unknown |

- Objects are JSON with every schema field under its schema name plus `"id"` (a string). Omitted
  optional fields are absent from the output.
- Ids are per entity, sequential strings `"1"`, `"2"`, ...; an id is never reused after DELETE and a
  rejected request must not consume an id.
- Validation: required field missing or `null` -> error; wrong JSON type (including a float for an
  int, a number for a string, a string for a bool) -> error; string length / int value outside
  `min`/`max` -> error; string not in `enum` -> error. Unknown extra fields are ignored. `null` for an
  optional field means absent.
- Errors: status 400 with body `{"errors":[{"field":"<name>","msg":"<text>"}]}`; every offending field
  gets an entry with a non-empty `msg`. A body that is not a JSON object gives 400 with at least one
  error (field may be empty). Unknown ids give 404 (any JSON body).
- All responses with a body use `Content-Type: application/json`.
- Validation lives in Go code per entity; do not read `schema.json` at runtime.
- Requires Go 1.22 path patterns (`GET /users/{id}`); go.mod already says `go 1.22`.

## Required files (all in `api/`)

For each entity `<name>` in `user product order invoice ticket`:

- `<name>.go`: the exported type (`User`, `Product`, `Order`, `Invoice`, `Ticket`) and a method
  `Validate() []FieldError`;
- `<name>_handlers.go`: the HTTP handlers for that entity;
- `<name>_test.go`: your own tests for that entity.

Plus shared files of your choice (router, store, validation helpers, `FieldError{Field, Msg string}`
with JSON tags `field` and `msg`).
