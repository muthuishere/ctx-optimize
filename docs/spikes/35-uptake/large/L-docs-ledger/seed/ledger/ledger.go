// Package ledger implements a small double-entry bookkeeping ledger.
//
// Amounts are integer minor units (cents) held in Money. A Transaction is a
// set of Entry values that must balance: total debits equal total credits.
package ledger

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	// MaxEntries is the largest number of entries one Transaction may hold.
	MaxEntries = 64
	// DefaultCurrency is the currency code of a Ledger built without WithCurrency.
	DefaultCurrency = "USD"
)

var (
	// ErrNotFound is returned when an account or transaction does not exist.
	ErrNotFound = errors.New("ledger: not found")
	// ErrUnbalanced is returned when debits and credits of a transaction differ.
	ErrUnbalanced = errors.New("ledger: unbalanced transaction")
	// ErrClosed is returned when posting to a closed ledger.
	ErrClosed = errors.New("ledger: closed")
	// ErrDuplicate is returned when an account or transaction ID is reused.
	ErrDuplicate = errors.New("ledger: duplicate id")
	// ErrInvalid is returned for malformed input such as a bad amount.
	ErrInvalid = errors.New("ledger: invalid input")
)

// Kind is the side of an entry: Debit or Credit.
type Kind int

const (
	// Debit is the left side of the books.
	Debit Kind = iota
	// Credit is the right side of the books.
	Credit
)

// String returns "debit" or "credit".
func (k Kind) String() string {
	if k == Credit {
		return "credit"
	}
	return "debit"
}

// Opposite returns the other side: Credit for Debit and vice versa.
func (k Kind) Opposite() Kind {
	if k == Debit {
		return Credit
	}
	return Debit
}

// Money is an amount in minor units (cents). It may be negative.
type Money int64

// String formats m as a decimal with two fraction digits, e.g. "-12.05".
func (m Money) String() string {
	sign := ""
	v := int64(m)
	if v < 0 {
		sign, v = "-", -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// ParseMoney parses "12", "12.3" or "12.34" (optionally signed) into Money.
// More than two fraction digits or non-numeric text yields ErrInvalid.
func ParseMoney(s string) (Money, error) {
	s = strings.TrimSpace(s)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(frac) > 2 {
		return 0, fmt.Errorf("%w: %q", ErrInvalid, s)
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w < 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalid, s)
	}
	f := int64(0)
	if frac != "" {
		f, err = strconv.ParseInt(frac+strings.Repeat("0", 2-len(frac)), 10, 64)
		if err != nil || f < 0 {
			return 0, fmt.Errorf("%w: %q", ErrInvalid, s)
		}
	}
	m := Money(w*100 + f)
	if neg {
		m = -m
	}
	return m, nil
}

// Account is a named bucket of entries with a normal balance side.
type Account struct {
	ID     string
	Name   string
	Normal Kind
}

// Entry moves Amount on one side of one account.
type Entry struct {
	Account string
	Kind    Kind
	Amount  Money
}

// Transaction is a balanced group of entries with an ID and a memo.
type Transaction struct {
	ID      string
	Memo    string
	Entries []Entry
}

// Total returns the sum of the debit amounts of t.
func (t Transaction) Total() Money {
	var sum Money
	for _, e := range t.Entries {
		if e.Kind == Debit {
			sum += e.Amount
		}
	}
	return sum
}

// Validate checks t: at least two entries, at most MaxEntries, positive
// amounts, an ID, and equal debit and credit totals (else ErrUnbalanced).
func (t Transaction) Validate() error {
	if t.ID == "" || len(t.Entries) < 2 || len(t.Entries) > MaxEntries {
		return fmt.Errorf("%w: transaction %q", ErrInvalid, t.ID)
	}
	var debit, credit Money
	for _, e := range t.Entries {
		if e.Amount <= 0 {
			return fmt.Errorf("%w: amount %s", ErrInvalid, e.Amount)
		}
		if e.Kind == Debit {
			debit += e.Amount
		} else {
			credit += e.Amount
		}
	}
	if debit != credit {
		return fmt.Errorf("%w: debit %s, credit %s", ErrUnbalanced, debit, credit)
	}
	return nil
}

// Option configures a Ledger in New.
type Option func(*Ledger)

// WithCurrency sets the ledger currency code, e.g. "EUR".
func WithCurrency(code string) Option {
	return func(l *Ledger) { l.currency = code }
}

// Ledger holds accounts and the transactions posted against them. It is not
// safe for concurrent use.
type Ledger struct {
	currency string
	closed   bool
	accounts map[string]Account
	balances map[string]Money
	txs      []Transaction
	seen     map[string]bool
}

// New returns an empty open Ledger.
func New(opts ...Option) *Ledger {
	l := &Ledger{
		currency: DefaultCurrency,
		accounts: map[string]Account{},
		balances: map[string]Money{},
		seen:     map[string]bool{},
	}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Currency returns the ledger currency code.
func (l *Ledger) Currency() string { return l.currency }

// Open adds an account. A reused ID yields ErrDuplicate; an empty one ErrInvalid.
func (l *Ledger) Open(a Account) error {
	if a.ID == "" {
		return fmt.Errorf("%w: empty account id", ErrInvalid)
	}
	if _, ok := l.accounts[a.ID]; ok {
		return fmt.Errorf("%w: account %q", ErrDuplicate, a.ID)
	}
	l.accounts[a.ID] = a
	return nil
}

// Account returns the account with the given ID, or ErrNotFound.
func (l *Ledger) Account(id string) (Account, error) {
	a, ok := l.accounts[id]
	if !ok {
		return Account{}, fmt.Errorf("%w: account %q", ErrNotFound, id)
	}
	return a, nil
}

// Accounts returns all accounts sorted by ID.
func (l *Ledger) Accounts() []Account {
	out := make([]Account, 0, len(l.accounts))
	for _, a := range l.accounts {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Post validates tx and applies it atomically: either every entry lands or
// none does. It returns ErrClosed, ErrDuplicate, ErrNotFound or a Validate error.
func (l *Ledger) Post(tx Transaction) error {
	if l.closed {
		return ErrClosed
	}
	if err := tx.Validate(); err != nil {
		return err
	}
	if l.seen[tx.ID] {
		return fmt.Errorf("%w: transaction %q", ErrDuplicate, tx.ID)
	}
	for _, e := range tx.Entries {
		if _, ok := l.accounts[e.Account]; !ok {
			return fmt.Errorf("%w: account %q", ErrNotFound, e.Account)
		}
	}
	for _, e := range tx.Entries {
		if e.Kind == l.accounts[e.Account].Normal {
			l.balances[e.Account] += e.Amount
		} else {
			l.balances[e.Account] -= e.Amount
		}
	}
	l.seen[tx.ID] = true
	l.txs = append(l.txs, tx)
	return nil
}

// Balance returns the account balance on its normal side.
func (l *Ledger) Balance(id string) (Money, error) {
	if _, err := l.Account(id); err != nil {
		return 0, err
	}
	return l.balances[id], nil
}

// Transactions returns a copy of the posted transactions in posting order.
func (l *Ledger) Transactions() []Transaction {
	return append([]Transaction(nil), l.txs...)
}

// TrialBalance returns the total of all debit-normal and all credit-normal
// balances; in a consistent ledger the two are equal.
func (l *Ledger) TrialBalance() (debits, credits Money) {
	for id, a := range l.accounts {
		if a.Normal == Debit {
			debits += l.balances[id]
		} else {
			credits += l.balances[id]
		}
	}
	return debits, credits
}

// Close stops further posting. Reads keep working.
func (l *Ledger) Close() { l.closed = true }
