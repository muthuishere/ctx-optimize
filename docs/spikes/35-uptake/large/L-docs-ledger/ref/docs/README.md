# ledger

`ledger` is a small double-entry bookkeeping package for Go. It keeps money as
integer cents, refuses transactions that do not balance, and applies each
transaction atomically.

## Documents

- [API reference](API.md): every exported type, function, method, constant and
  error, one section each.
- [Guide](GUIDE.md): worked examples, from a first posting to error handling.

The source lives in [ledger/ledger.go](../ledger/ledger.go).

## Quick start

```go
l := ledger.New()
_ = l.Open(ledger.Account{ID: "cash", Name: "Cash", Normal: ledger.Debit})
_ = l.Open(ledger.Account{ID: "sales", Name: "Sales", Normal: ledger.Credit})

err := l.Post(ledger.Transaction{
	ID:   "t1",
	Memo: "first sale",
	Entries: []ledger.Entry{
		{Account: "cash", Kind: ledger.Debit, Amount: 1250},
		{Account: "sales", Kind: ledger.Credit, Amount: 1250},
	},
})
if err != nil {
	panic(err)
}
bal, _ := l.Balance("cash")
fmt.Println(bal) // 12.50
```

## Core ideas

1. **Money is an integer.** [Money](API.md#money) counts cents, so there is no
   floating point rounding. Use [ParseMoney](API.md#parsemoney) to read text.
2. **Every transaction balances.** [Transaction.Validate](API.md#transactionvalidate)
   requires total debits to equal total credits, otherwise the post fails with
   [ErrUnbalanced](API.md#errunbalanced).
3. **Posting is all or nothing.** [Ledger.Post](API.md#ledgerpost) checks
   everything first and only then changes any balance.
4. **Balances follow the account's normal side.** An account declared with
   `Normal: Debit` grows on debits and shrinks on credits; see
   [Ledger.Balance](API.md#ledgerbalance).

## Where to go next

| You want to | Read |
| --- | --- |
| Look up a signature | [API.md](API.md) |
| See complete programs | [GUIDE.md](GUIDE.md) |
| Handle failures | [GUIDE.md](GUIDE.md) and [ErrNotFound](API.md#errnotfound) |
| Check the trial balance | [Ledger.TrialBalance](API.md#ledgertrialbalance) |

## Limits and non-goals

- A ledger is not safe for concurrent use; wrap it in a mutex if several
  goroutines post.
- There is one currency per ledger, set with [WithCurrency](API.md#withcurrency).
  Amounts in different currencies are never mixed.
- There is no persistence: the ledger lives in memory. Use
  [Ledger.Transactions](API.md#ledgertransactions) to export what was posted.
- A single transaction holds at most [MaxEntries](API.md#maxentries) entries.
