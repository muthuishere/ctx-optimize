# API reference

Package `ledger`, import path `fx/ledger`. See the [README](README.md) for an
overview and the [guide](GUIDE.md) for worked examples. Sections are ordered:
constants, errors, types and their methods, then constructors and the Ledger.

## Constants

### MaxEntries

```go
const MaxEntries = 64
```

The largest number of entries one [Transaction](API.md#transaction) may hold.
[Transaction.Validate](API.md#transactionvalidate) rejects more than this with
[ErrInvalid](API.md#errinvalid).

### DefaultCurrency

```go
const DefaultCurrency = "USD"
```

The currency code of a ledger created without [WithCurrency](API.md#withcurrency).
Read it back with [Ledger.Currency](API.md#ledgercurrency).

## Errors

All errors are sentinel values. Functions wrap them with `fmt.Errorf("%w: ...")`,
so test with `errors.Is`, never with `==` on a returned error.

### ErrNotFound

Returned when an account is missing, by [Ledger.Account](API.md#ledgeraccount),
[Ledger.Balance](API.md#ledgerbalance) and [Ledger.Post](API.md#ledgerpost) (an
entry names an unknown account).

### ErrUnbalanced

Returned by [Transaction.Validate](API.md#transactionvalidate), and therefore by
[Ledger.Post](API.md#ledgerpost), when total debits differ from total credits.
The message includes both totals.

### ErrClosed

Returned by [Ledger.Post](API.md#ledgerpost) after [Ledger.Close](API.md#ledgerclose)
was called. It is returned unwrapped, so `err == ledger.ErrClosed` also works.

### ErrDuplicate

Returned when an ID is reused: an account ID passed to
[Ledger.Open](API.md#ledgeropen) twice, or a transaction ID passed to
[Ledger.Post](API.md#ledgerpost) twice.

### ErrInvalid

Returned for malformed input: an empty account or transaction ID, fewer than two
entries, more than [MaxEntries](API.md#maxentries), a non-positive amount, or text
that [ParseMoney](API.md#parsemoney) cannot read.

## Kind

### Kind

```go
type Kind int
```

The side of an entry. There are exactly two values, [Debit](API.md#debit) and
[Credit](API.md#credit). The zero value is Debit.

### Debit

```go
const Debit Kind = iota
```

The left side of the books. Asset and expense accounts normally grow on debits.

### Credit

The right side of the books. Liability, equity and revenue accounts normally grow
on credits. It is the second value of the same `iota` block as [Debit](API.md#debit).

### Kind.String

```go
func (k Kind) String() string
```

Returns `"debit"` or `"credit"`. Any value other than Credit prints as `"debit"`.
Handy in log lines and with `%v`.

### Kind.Opposite

```go
func (k Kind) Opposite() Kind
```

Returns the other side: Credit for Debit, Debit for Credit. Use it to build the
balancing half of a [Transaction](API.md#transaction) without repeating yourself.

## Money

### Money

```go
type Money int64
```

An amount in cents. It may be negative, for example a reversed balance. Because
it is an integer type, arithmetic with `+` and `-` is exact.

### Money.String

```go
func (m Money) String() string
```

Formats the amount with two fraction digits: `Money(1250)` prints `12.50`,
`Money(-5)` prints `-0.05` and `Money(0)` prints `0.00`. No currency symbol is
added; the code is on the ledger, see [Ledger.Currency](API.md#ledgercurrency).

### ParseMoney

```go
func ParseMoney(s string) (Money, error)
```

Parses `"12"`, `"12.3"` or `"12.34"`, with an optional leading `-`, into
[Money](API.md#money). Surrounding spaces are trimmed. One fraction digit is
padded, so `"12.3"` is 1230 cents. More than two fraction digits, an empty
integer part or any non-digit returns zero and [ErrInvalid](API.md#errinvalid).

## Records

### Account

```go
type Account struct {
	ID     string
	Name   string
	Normal Kind
}
```

A named bucket. `ID` is the key used by entries and must be non-empty and unique.
`Normal` is the [Kind](API.md#kind) on which the balance grows. Register accounts
with [Ledger.Open](API.md#ledgeropen).

### Entry

```go
type Entry struct {
	Account string
	Kind    Kind
	Amount  Money
}
```

One movement on one account: `Account` is an account ID, `Kind` the side and
`Amount` a strictly positive [Money](API.md#money). Direction lives in `Kind`,
never in the sign of the amount.

### Transaction

```go
type Transaction struct {
	ID      string
	Memo    string
	Entries []Entry
}
```

A balanced group of [Entry](API.md#entry) values. `ID` must be unique per ledger;
`Memo` is free text and is not validated. Post it with
[Ledger.Post](API.md#ledgerpost).

### Transaction.Total

```go
func (t Transaction) Total() Money
```

Returns the sum of the debit amounts. For a valid transaction this equals the sum
of the credit amounts, so it is "how much moved". It does no validation and works
on a transaction that would fail [Transaction.Validate](API.md#transactionvalidate).

### Transaction.Validate

```go
func (t Transaction) Validate() error
```

Checks the transaction without touching any ledger. Order of checks: non-empty ID,
between 2 and [MaxEntries](API.md#maxentries) entries, every amount above zero
([ErrInvalid](API.md#errinvalid)), then equal totals
([ErrUnbalanced](API.md#errunbalanced)). It does not check that accounts exist;
[Ledger.Post](API.md#ledgerpost) does that.

## Ledger

### Option

```go
type Option func(*Ledger)
```

A functional option accepted by [New](API.md#new). The only provided option is
[WithCurrency](API.md#withcurrency).

### WithCurrency

```go
func WithCurrency(code string) Option
```

Sets the currency code, for example `"EUR"`. The code is stored as given; it is
not checked against ISO 4217.

### Ledger

```go
type Ledger struct { /* unexported */ }
```

Holds accounts, balances and posted transactions. Create it with
[New](API.md#new); the zero value is not usable because its maps are nil. Not
safe for concurrent use.

### New

```go
func New(opts ...Option) *Ledger
```

Returns an empty, open ledger. Options apply in order, so a later
[WithCurrency](API.md#withcurrency) wins. Without options the currency is
[DefaultCurrency](API.md#defaultcurrency).

### Ledger.Currency

```go
func (l *Ledger) Currency() string
```

Returns the currency code set at construction.

### Ledger.Open

```go
func (l *Ledger) Open(a Account) error
```

Adds an [Account](API.md#account). Returns [ErrInvalid](API.md#errinvalid) for an
empty ID and [ErrDuplicate](API.md#errduplicate) when the ID exists. A new account
starts at a zero balance. Opening is still allowed after
[Ledger.Close](API.md#ledgerclose).

### Ledger.Account

```go
func (l *Ledger) Account(id string) (Account, error)
```

Looks an account up by ID. Returns [ErrNotFound](API.md#errnotfound) and the zero
Account if it does not exist.

### Ledger.Accounts

```go
func (l *Ledger) Accounts() []Account
```

Returns every account sorted by ID, as a fresh slice you may modify. Order is
deterministic, which makes it suitable for reports and golden tests.

### Ledger.Post

```go
func (l *Ledger) Post(tx Transaction) error
```

Validates and applies a [Transaction](API.md#transaction). Checks run in this
order: ledger open ([ErrClosed](API.md#errclosed)),
[Transaction.Validate](API.md#transactionvalidate), unseen ID
([ErrDuplicate](API.md#errduplicate)), every account known
([ErrNotFound](API.md#errnotfound)). Only when all pass are balances changed, so a
failed post leaves the ledger untouched. An entry whose [Kind](API.md#kind) equals
the account's `Normal` adds to the balance; the opposite kind subtracts.

### Ledger.Balance

```go
func (l *Ledger) Balance(id string) (Money, error)
```

Returns the balance of an account measured on its normal side, so a debit-normal
cash account that received 12.50 debited reports `12.50`. A balance can be
negative when an account is overdrawn. Unknown IDs return
[ErrNotFound](API.md#errnotfound).

### Ledger.Transactions

```go
func (l *Ledger) Transactions() []Transaction
```

Returns a copy of the slice of posted transactions in posting order. The entries
inside each [Transaction](API.md#transaction) are shared with the ledger, so treat
them as read-only.

### Ledger.TrialBalance

```go
func (l *Ledger) TrialBalance() (debits, credits Money)
```

Returns the sum of balances of debit-normal accounts and the sum of balances of
credit-normal accounts. If every transaction was valid and posted through
[Ledger.Post](API.md#ledgerpost), the two numbers are equal; a mismatch means
state was corrupted.

### Ledger.Close

```go
func (l *Ledger) Close()
```

Marks the ledger closed. Later [Ledger.Post](API.md#ledgerpost) calls return
[ErrClosed](API.md#errclosed). Reads such as [Ledger.Balance](API.md#ledgerbalance)
keep working. There is no reopen.
