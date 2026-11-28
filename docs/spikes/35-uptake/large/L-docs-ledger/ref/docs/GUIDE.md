# Guide

Worked examples for the `ledger` package. Look up exact signatures in the
[API reference](API.md); start from the [README](README.md) if you are new.
Every example assumes this setup and the imports `errors`, `fmt` and `fx/ledger`.

```go
func newBooks() *ledger.Ledger {
	l := ledger.New(ledger.WithCurrency("EUR"))
	_ = l.Open(ledger.Account{ID: "cash", Name: "Cash", Normal: ledger.Debit})
	_ = l.Open(ledger.Account{ID: "sales", Name: "Sales", Normal: ledger.Credit})
	_ = l.Open(ledger.Account{ID: "rent", Name: "Rent", Normal: ledger.Debit})
	return l
}
```

This uses [New](API.md#new), [WithCurrency](API.md#withcurrency) and
[Ledger.Open](API.md#ledgeropen).

## Example 1: post a sale and read the balance

A sale debits cash and credits sales for the same amount.

```go
l := newBooks()
err := l.Post(ledger.Transaction{
	ID:   "sale-1",
	Memo: "coffee beans",
	Entries: []ledger.Entry{
		{Account: "cash", Kind: ledger.Debit, Amount: 1250},
		{Account: "sales", Kind: ledger.Credit, Amount: 1250},
	},
})
if err != nil {
	return err
}
cash, _ := l.Balance("cash")
sales, _ := l.Balance("sales")
fmt.Println(cash, sales, l.Currency()) // 12.50 12.50 EUR
```

Both accounts show 12.50 because [Ledger.Balance](API.md#ledgerbalance) measures
each on its own normal side: cash grew on a debit, sales grew on a credit.

## Example 2: pay rent, going negative

Paying rent debits the rent expense and credits cash. Cash was debit-normal, so a
credit lowers it.

```go
_ = l.Post(ledger.Transaction{
	ID: "rent-1",
	Entries: []ledger.Entry{
		{Account: "rent", Kind: ledger.Debit, Amount: 2000},
		{Account: "cash", Kind: ledger.Credit, Amount: 2000},
	},
})
cash, _ := l.Balance("cash")
fmt.Println(cash) // -7.50
```

Nothing stops an account going below zero; the ledger records facts. Check
[Money.String](API.md#moneystring) for how negative amounts print.

## Example 3: parse user input

Amounts typed by a person are text. [ParseMoney](API.md#parsemoney) converts them
and rejects anything with more than two decimals.

```go
for _, in := range []string{"12", "12.3", "12.34", "12.345", "abc"} {
	m, err := ledger.ParseMoney(in)
	if errors.Is(err, ledger.ErrInvalid) {
		fmt.Printf("%q: rejected\n", in)
		continue
	}
	fmt.Printf("%q: %s\n", in, m)
}
// "12": 12.00
// "12.3": 12.30
// "12.34": 12.34
// "12.345": rejected
// "abc": rejected
```

## Example 4: unbalanced and unknown accounts

Errors are sentinels wrapped with context, so branch with `errors.Is`. See
[ErrUnbalanced](API.md#errunbalanced) and [ErrNotFound](API.md#errnotfound).

```go
err := l.Post(ledger.Transaction{
	ID: "bad-1",
	Entries: []ledger.Entry{
		{Account: "cash", Kind: ledger.Debit, Amount: 100},
		{Account: "sales", Kind: ledger.Credit, Amount: 90},
	},
})
fmt.Println(errors.Is(err, ledger.ErrUnbalanced)) // true

err = l.Post(ledger.Transaction{
	ID: "bad-2",
	Entries: []ledger.Entry{
		{Account: "cash", Kind: ledger.Debit, Amount: 100},
		{Account: "nope", Kind: ledger.Credit, Amount: 100},
	},
})
fmt.Println(errors.Is(err, ledger.ErrNotFound)) // true
```

Because [Ledger.Post](API.md#ledgerpost) is atomic, the cash account is unchanged
after both failures.

## Example 5: idempotent posting with duplicate IDs

Retrying a post after a timeout is safe: the second attempt fails with
[ErrDuplicate](API.md#errduplicate) instead of double counting.

```go
tx := ledger.Transaction{
	ID: "sale-2",
	Entries: []ledger.Entry{
		{Account: "cash", Kind: ledger.Debit, Amount: 500},
		{Account: "sales", Kind: ledger.Credit, Amount: 500},
	},
}
fmt.Println(l.Post(tx))                                   // <nil>
fmt.Println(errors.Is(l.Post(tx), ledger.ErrDuplicate))   // true
```

## Example 6: report and verify

Use [Ledger.Accounts](API.md#ledgeraccounts) for a stable listing and
[Ledger.TrialBalance](API.md#ledgertrialbalance) as a self check.

```go
for _, a := range l.Accounts() {
	b, _ := l.Balance(a.ID)
	fmt.Printf("%-6s %-5s %s\n", a.ID, a.Normal, b)
}
d, c := l.TrialBalance()
fmt.Println(d == c, d, c)
```

Accounts print sorted by ID: cash, rent, sales. Debit-normal balances (cash, rent)
sum on the left and credit-normal ones (sales) on the right, and for valid
postings the two sides match.

## Closing the books

After the period ends, call [Ledger.Close](API.md#ledgerclose). Later posts return
[ErrClosed](API.md#errclosed) but reads still work, so reports can be produced from
the frozen state with [Ledger.Transactions](API.md#ledgertransactions).

```go
l.Close()
err := l.Post(ledger.Transaction{ID: "late"})
fmt.Println(err == ledger.ErrClosed) // true
```

Note that the closed check runs before validation, so even an invalid transaction
reports `ErrClosed` here.

## Tips

- Build the second half of a transaction with [Kind.Opposite](API.md#kindopposite)
  when generating entries in a loop.
- Use [Transaction.Total](API.md#transactiontotal) to show "how much moved" in a
  receipt without recomputing it.
- Run [Transaction.Validate](API.md#transactionvalidate) in a form handler to give
  fast feedback before touching the ledger.
- Keep at most [MaxEntries](API.md#maxentries) lines per transaction; split bigger
  batches into several balanced transactions.
- The package source is short enough to read: [ledger.go](../ledger/ledger.go).

Back to the [README](README.md) or the [API reference](API.md).
