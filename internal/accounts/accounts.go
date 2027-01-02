package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// The account kinds.
const (
	KindChecking  = "checking"
	KindSavings   = "savings"
	KindCard      = "card"
	KindLoan      = "loan"
	KindPromotion = "promotion"
)

func validKind(k string) bool {
	switch k {
	case KindChecking, KindSavings, KindCard, KindLoan, KindPromotion:
		return true
	}
	return false
}

const maxName = 60

// Account is an account as one actor sees it. Rights is the actor's rights.
// Balance keeps the bank's sign: negative when owed on a card or loan.
// Balance is the latest synced balance. For a manual account it is the latest
// confirmed balance outside any promotion, or the latest prediction after it,
// plus the manually added transactions and linked payments since, up to today;
// BalanceOn is then the day of that confirmed balance or prediction, and
// Predicted is true when a prediction is part of it. Expected transactions
// never count. Balance is 0 with a zero BalanceOn when there is none.
// StartingBalance and StartingOn are the balance a manual account was added
// with: its first confirmed balance outside any promotion. StartingOn is zero
// on a synced account. EarlierBalance is a synced account's balance before
// the posted transactions myFi holds: the bank's balance less their sum, as
// of EarlierOn, the day of the earliest. EarlierOn is zero on a manual
// account, and when the transactions make the whole balance.
type Account struct {
	ID              int64
	OwnerID         money.PersonID
	OwnerName       string
	ConnectionID    *int64
	BankName        string
	Name            string
	DisplayName     *string
	Kind            string
	KindConfirmed   bool
	Currency        string
	Manual          bool
	Hidden          bool
	Balance         money.Cents
	Available       *money.Cents
	BalanceOn       time.Time
	StartingBalance money.Cents
	StartingOn      time.Time
	EarlierBalance  money.Cents
	EarlierOn       time.Time
	LastSyncedAt    *time.Time
	CreatedAt       time.Time
	Rights          Rights
	Predicted       bool
	// LoanType is a loan's type from its details, nil for other kinds and
	// for a loan whose type is not chosen.
	LoanType *string
	// BankSite is the bank's website from SimpleFIN, nil when it sent none.
	// LoginLink is the login page a person saved, nil when none.
	BankSite, LoginLink *string
}

// ShownName is the name people see: the display name when set, else the
// bank's name for the account.
func (a Account) ShownName() string {
	if a.DisplayName != nil {
		return *a.DisplayName
	}
	return a.Name
}

// ManualInput creates a manual account. StartingBalance keeps the bank's
// sign: negative when owed on a card or loan.
type ManualInput struct {
	Name            string
	Kind            string
	StartingBalance money.Cents
	StartingOn      time.Time
	// Details and Promotions are set in the same transaction as the account.
	// Details follow SetDetails and each promotion follows AddPromotion, so a
	// kind refuses what it does not take.
	Details    *Details
	Promotions []PromotionInput
}

// AccountUpdate changes an account. Nil fields stay as they are. It has no
// field for a synced amount, date, description or balance: none is writable.
// DisplayName and LoginLink need edit rights and "" clears them. Kind and
// Hidden need the owner. Setting Kind, even to its current value, confirms it.
type AccountUpdate struct {
	DisplayName *string
	Kind        *string
	Hidden      *bool
	LoginLink   *string
}

const accountColumns = `a.id, a.owner_id, o.display_name, a.connection_id, a.bank_name, a.name, a.display_name,
	a.kind, a.kind_confirmed, a.currency, a.manual, a.hidden,
	coalesce(b.bal, 0), b.avail, b.day, a.last_synced_at, a.created_at,
	case when a.owner_id = $1 then 'owner' else s.rights end,
	(select loan_type from account_details where account_id = a.id), a.bank_site, a.login_link`

const accountFrom = `from accounts a
	join people o on o.id = a.owner_id
	left join account_shares s on s.account_id = a.id and s.person_id = $1
	left join lateral (
		select bal, avail, day from (
			select balance_cents bal, available_cents avail, day, 0 tie from account_balances
				where account_id = a.id and not a.manual
			union all
			select balance_cents, null, on_day, id from confirmed_balances
				where account_id = a.id and a.manual and promotion_id is null
		) x order by day desc, tie desc limit 1
	) b on true`

func scanAccount(row pgx.Row) (Account, error) {
	var a Account
	var owner int64
	var avail *int64
	var day *time.Time
	var balance int64
	var rights string
	err := row.Scan(&a.ID, &owner, &a.OwnerName, &a.ConnectionID, &a.BankName, &a.Name, &a.DisplayName,
		&a.Kind, &a.KindConfirmed, &a.Currency, &a.Manual, &a.Hidden,
		&balance, &avail, &day, &a.LastSyncedAt, &a.CreatedAt, &rights, &a.LoanType, &a.BankSite, &a.LoginLink)
	if err != nil {
		return Account{}, err
	}
	a.OwnerID = money.PersonID(owner)
	a.Balance = money.Cents(balance)
	if avail != nil {
		v := money.Cents(*avail)
		a.Available = &v
	}
	if day != nil {
		a.BalanceOn = *day
	}
	a.Rights = Rights(rights)
	return a, nil
}

// getAccount reads one account the actor can see, with balances as of today.
func getAccount(ctx context.Context, q querier, actor money.PersonID, id int64, today time.Time) (Account, error) {
	if _, err := rightsOn(ctx, q, actor, id); err != nil {
		return Account{}, err
	}
	a, err := scanAccount(q.QueryRow(ctx, `select `+accountColumns+` `+accountFrom+` where a.id = $2`, int64(actor), id))
	if err != nil {
		return Account{}, fmt.Errorf("read account %d: %w", id, err)
	}
	if err := fillManual(ctx, q, &a, today); err != nil {
		return Account{}, err
	}
	return a, nil
}

// ListAccounts lists the accounts the actor can see in a view. Hidden accounts
// show only to their owner. Removed accounts never show. The actor's own come
// first, then by kind, then by name.
func (s *Service) ListAccounts(ctx context.Context, actor money.PersonID, v View) ([]Account, error) {
	if v != ViewOurs && v != ViewMine {
		return nil, &ValidationError{Field: "view", Message: "Choose ours or mine."}
	}
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	var out []Account
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		out, err = listAccounts(ctx, tx, actor, v, true, s.today())
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// listAccounts lists the accounts the actor can see in a view. withHidden
// adds the actor's own hidden accounts; others' hidden accounts never show.
// Balances are as of today.
func listAccounts(ctx context.Context, q querier, actor money.PersonID, v View, withHidden bool, today time.Time) ([]Account, error) {
	out := []Account{}
	err := func() error {
		rows, err := q.Query(ctx, `select `+accountColumns+` `+accountFrom+`
			where a.removed_at is null
			  and (a.owner_id = $1 or ($2 = 'ours' and not a.hidden and s.person_id is not null))
			  and ($3 or not a.hidden)
			order by (a.owner_id <> $1),
			  case a.kind when 'checking' then 1 when 'savings' then 2 when 'card' then 3 when 'loan' then 4 else 5 end,
			  lower(coalesce(a.display_name, a.name)), a.id`, int64(actor), string(v), withHidden)
		if err != nil {
			return fmt.Errorf("list accounts: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAccount(rows)
			if err != nil {
				return fmt.Errorf("scan account: %w", err)
			}
			out = append(out, a)
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	for i := range out {
		if err := fillManual(ctx, q, &out[i], today); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetAccount returns one account. Without rights on it, the answer is
// ErrNotFound.
func (s *Service) GetAccount(ctx context.Context, actor money.PersonID, id int64) (Account, error) {
	var a Account
	err := s.readAccount(ctx, actor, id, RightsView, func(tx pgx.Tx, _ Rights) (err error) {
		a, err = getAccount(ctx, tx, actor, id, s.today())
		return err
	})
	return a, err
}

// CreateManual creates a manual US dollar account owned by the actor, with a
// confirmed starting balance. Details and promotions, when
// given, are stored in the same transaction: a part that fails leaves nothing
// behind, and its validation error names the field with a prefix such as
// "details.dueDay" or "promotions[1].endOn".
func (s *Service) CreateManual(ctx context.Context, actor money.PersonID, in ManualInput) (Account, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return Account{}, err
	}
	name := strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxName {
		return Account{}, &ValidationError{Field: "name", Message: "A name is 1 to 60 characters."}
	}
	if !validKind(in.Kind) {
		return Account{}, &ValidationError{Field: "kind", Message: "Choose checking, savings, card, loan, or promotion."}
	}
	if in.StartingOn.IsZero() {
		return Account{}, &ValidationError{Field: "startingOn", Message: "Enter the date of the starting balance."}
	}
	var out Account
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var id int64
		if err := tx.QueryRow(ctx, `insert into accounts (owner_id, bank_name, name, kind, kind_confirmed, manual)
			values ($1, 'Manual', $2, $3, true, true) returning id`, int64(actor), name, in.Kind).Scan(&id); err != nil {
			return fmt.Errorf("create account: %w", err)
		}
		on := time.Date(in.StartingOn.Year(), in.StartingOn.Month(), in.StartingOn.Day(), 0, 0, 0, 0, time.UTC)
		if _, err := tx.Exec(ctx, `insert into confirmed_balances (account_id, on_day, balance_cents, confirmed_by)
			values ($1, $2, $3, $4)`, id, on, int64(in.StartingBalance), int64(actor)); err != nil {
			return fmt.Errorf("store starting balance: %w", err)
		}
		if err := record(ctx, tx, id, &actor, ActionCreated, nil, createdRecord{name, in.Kind, in.StartingBalance, on.Format(time.DateOnly)}); err != nil {
			return err
		}
		if in.Details != nil {
			if err := s.setDetailsTx(ctx, tx, actor, id, *in.Details); err != nil {
				return prefixField(err, "details.")
			}
		}
		for i, p := range in.Promotions {
			if _, err := s.addPromotionTx(ctx, tx, actor, id, p); err != nil {
				return prefixField(err, fmt.Sprintf("promotions[%d].", i))
			}
		}
		var err error
		out, err = getAccount(ctx, tx, actor, id, s.today())
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return out, nil
}

// prefixField puts prefix before the field of a ValidationError, so the caller
// sees which part of a request failed. Other errors pass unchanged.
func prefixField(err error, prefix string) error {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return &ValidationError{Field: prefix + ve.Field, Message: ve.Message}
	}
	return err
}

type createdRecord struct {
	Name            string      `json:"name"`
	Kind            string      `json:"kind"`
	StartingBalance money.Cents `json:"startingBalanceCents"`
	StartingOn      string      `json:"startingOn"`
}

// UpdateAccount changes an account's display name or login page (edit rights), kind or
// hidden flag (owner). Each change writes a history row. A value that does not
// change writes nothing. A new kind removes the details it would refuse, and
// a card's promotions and planned payments when it stops being a card; the
// kind's history row names what went. Savings deposits into or from the account
// end with a new kind, and those of a person who no longer sees a hidden one.
func (s *Service) UpdateAccount(ctx context.Context, actor money.PersonID, id int64, in AccountUpdate) (Account, error) {
	var out Account
	err := s.writePaying(ctx, actor, id, RightsView, func(tx pgx.Tx, have Rights) error {
		if (in.DisplayName != nil || in.LoginLink != nil) && !have.atLeast(RightsEdit) {
			return ErrForbidden
		}
		if (in.Kind != nil || in.Hidden != nil) && have != RightsOwner {
			return ErrForbidden
		}
		var name *string
		if in.DisplayName != nil {
			n := strings.TrimSpace(*in.DisplayName)
			if n == "" && *in.DisplayName != "" {
				return &ValidationError{Field: "displayName", Message: "A name is 1 to 60 characters."}
			}
			if n != "" {
				if c := utf8.RuneCountInString(n); c > maxName {
					return &ValidationError{Field: "displayName", Message: "A name is 1 to 60 characters."}
				}
				name = &n
			}
		}
		var login *string
		if in.LoginLink != nil && strings.TrimSpace(*in.LoginLink) != "" {
			l, ok := webLink(*in.LoginLink)
			if !ok {
				return &ValidationError{Field: "loginLink", Message: linkMessage}
			}
			login = &l
		}
		if in.Kind != nil && !validKind(*in.Kind) {
			return &ValidationError{Field: "kind", Message: "Choose checking, savings, card, loan, or promotion."}
		}
		var cur struct {
			display   *string
			kind      string
			confirmed bool
			hidden    bool
			login     *string
		}
		if err := tx.QueryRow(ctx, `select display_name, kind, kind_confirmed, hidden, login_link from accounts where id = $1`, id).
			Scan(&cur.display, &cur.kind, &cur.confirmed, &cur.hidden, &cur.login); err != nil {
			return fmt.Errorf("read account %d: %w", id, err)
		}
		if in.DisplayName != nil && !equalPtr(cur.display, name) {
			if _, err := tx.Exec(ctx, `update accounts set display_name = $2 where id = $1`, id, name); err != nil {
				return fmt.Errorf("rename account: %w", err)
			}
			if err := record(ctx, tx, id, &actor, ActionRenamed, nameRecord{cur.display}, nameRecord{name}); err != nil {
				return err
			}
		}
		if in.LoginLink != nil && !equalPtr(cur.login, login) {
			if _, err := tx.Exec(ctx, `update accounts set login_link = $2 where id = $1`, id, login); err != nil {
				return fmt.Errorf("set login page: %w", err)
			}
			if err := record(ctx, tx, id, &actor, ActionLoginLink, loginRecord{cur.login}, loginRecord{login}); err != nil {
				return err
			}
		}
		if in.Kind != nil && (*in.Kind != cur.kind || !cur.confirmed) {
			if _, err := tx.Exec(ctx, `update accounts set kind = $2, kind_confirmed = true where id = $1`, id, *in.Kind); err != nil {
				return fmt.Errorf("set kind: %w", err)
			}
			before := kindRecord{Kind: cur.kind, Confirmed: cur.confirmed}
			if *in.Kind != cur.kind {
				if err := endDeposits(ctx, tx, &actor, id, nil); err != nil {
					return err
				}
				if err := dropForKind(ctx, tx, id, cur.kind, *in.Kind, &before); err != nil {
					return err
				}
			}
			if err := record(ctx, tx, id, &actor, ActionKind, before, kindRecord{Kind: *in.Kind, Confirmed: true}); err != nil {
				return err
			}
		}
		if in.Kind != nil && *in.Kind != cur.kind || in.DisplayName != nil && !equalPtr(cur.display, name) {
			if err := s.followAccount(ctx, tx, actor, id, nil); err != nil {
				return err
			}
		}
		if in.Hidden != nil && *in.Hidden != cur.hidden {
			if _, err := tx.Exec(ctx, `update accounts set hidden = $2 where id = $1`, id, *in.Hidden); err != nil {
				return fmt.Errorf("set hidden: %w", err)
			}
			if err := record(ctx, tx, id, &actor, ActionHidden, hiddenRecord{cur.hidden}, hiddenRecord{*in.Hidden}); err != nil {
				return err
			}
			if *in.Hidden {
				if err := clearDefaults(ctx, tx, actor, id, nil); err != nil {
					return err
				}
				if err := clearBillAccounts(ctx, tx, id); err != nil {
					return err
				}
				if err := endLostDeposits(ctx, tx, actor, id); err != nil {
					return err
				}
			}
		}
		var err error
		out, err = getAccount(ctx, tx, actor, id, s.today())
		return err
	})
	if err != nil {
		return Account{}, err
	}
	return out, nil
}

type nameRecord struct {
	DisplayName *string `json:"displayName"`
}

// kindRecord is a kind change as history stores it. In Before, Details,
// Promotions and PlannedPayments are what the change removed.
type kindRecord struct {
	Kind            string            `json:"kind"`
	Confirmed       bool              `json:"confirmed"`
	Details         *detailsRecord    `json:"details,omitempty"`
	Promotions      []promotionRecord `json:"promotions,omitempty"`
	PlannedPayments []plannedRecord   `json:"plannedPayments,omitempty"`
	Escrow          []escrowRecord    `json:"escrow,omitempty"`
	SavingsRates    []rateRecord      `json:"savingsRates,omitempty"`
	InterestPick    *pickRecord       `json:"interestPick,omitempty"`
}

// dropForKind removes what an account of kind to would not take, when its
// kind changes from from: its due dates so far with their marks, details the new
// kind refuses, a card's promotions, their balances and its planned payments
// when it stops being a card, a loan's escrow when it stops being a loan, and a
// savings account's rates, interest pick, interest marks, dismissed deposit
// suggestions and promotions to pay off when it stops being savings. It adds the
// data it removed to rec.
func dropForKind(ctx context.Context, tx pgx.Tx, id int64, from, to string, rec *kindRecord) error {
	det, err := readDetails(ctx, tx, id)
	if err != nil {
		return err
	}
	if det != nil {
		if _, err := det.validate(to); err != nil {
			r := det.record()
			rec.Details = &r
			if _, err := tx.Exec(ctx, `delete from account_details where account_id = $1`, id); err != nil {
				return fmt.Errorf("remove details: %w", err)
			}
		}
	}
	if from != to {
		// The new kind has no due date before its details.
		for _, sql := range []string{
			`delete from due_terms where account_id = $1`,
			`delete from past_payoffs where account_id = $1`,
			`delete from due_handled where account_id = $1`,
			`delete from undone_marks where account_id = $1`,
			`delete from changed_details where account_id = $1`,
			`insert into due_terms (account_id) values ($1)`,
		} {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				return fmt.Errorf("remove the due dates of account %d: %w", id, err)
			}
		}
	}
	if from == KindLoan && to != KindLoan {
		escrow, err := readEscrow(ctx, tx, id)
		if err != nil {
			return err
		}
		for _, e := range escrow {
			rec.Escrow = append(rec.Escrow, e.record())
		}
		if _, err := tx.Exec(ctx, `delete from loan_escrow where account_id = $1`, id); err != nil {
			return fmt.Errorf("remove escrow: %w", err)
		}
	}
	if from == KindSavings && to != KindSavings {
		if err := dropSavings(ctx, tx, id, rec); err != nil {
			return err
		}
	}
	if from != KindCard || to == KindCard {
		return nil
	}
	promos, err := readPromotions(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, p := range promos {
		rec.Promotions = append(rec.Promotions, p.record())
	}
	err = collect(ctx, tx, `select due_on, amount_cents from planned_payments where account_id = $1 order by due_on`, id, func(r pgx.Rows) error {
		var on time.Time
		var amount int64
		if err := r.Scan(&on, &amount); err != nil {
			return err
		}
		c := money.Cents(amount)
		rec.PlannedPayments = append(rec.PlannedPayments, plannedRecord{on.Format(time.DateOnly), &c})
		return nil
	})
	if err != nil {
		return fmt.Errorf("read planned payments: %w", err)
	}
	for _, st := range []struct{ what, sql string }{
		{"promotion balances", `delete from confirmed_balances where account_id = $1 and promotion_id is not null`},
		{"promotions", `delete from promotions where account_id = $1`},
		{"planned payments", `delete from planned_payments where account_id = $1`},
	} {
		if _, err := tx.Exec(ctx, st.sql, id); err != nil {
			return fmt.Errorf("remove %s: %w", st.what, err)
		}
	}
	return nil
}

type hiddenRecord struct {
	Hidden bool `json:"hidden"`
}

func equalPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// removeSteps are the statements of RemoveAccount that take away the data of account $1.
var removeSteps = []struct{ what, sql string }{
	{"refresh bill links", `update bill_links set snap_account_name = (select coalesce(display_name, name) from accounts where id = $1),
		owner_sees = exists (select 1 from bill_dues d join bills b on b.id = d.bill_id join accounts a on a.id = $1
			where d.id = bill_due_id and ` + openTo("b.owner_id") + `)
		where transaction_id in (select id from transactions where account_id = $1)`},
	{"refresh payment links", `update payment_links set snap_account_name = (select coalesce(display_name, name) from accounts where id = $1),
		owner_sees = exists (select 1 from accounts target join accounts a on a.id = $1
			where target.id = target_account_id and ` + openTo("target.owner_id") + `)
		where transaction_id in (select id from transactions where account_id = $1)`},
	{"delete payment links to the account", `delete from payment_links where target_account_id = $1 and bill_due_id is null`},
	{"delete suggestions to the account", `delete from suggestions where (target_kind = 'payment' and target_id = $1)
		or (target_kind in ('transfer', 'expected') and target_id in (select id from transactions where account_id = $1))`},
	{"delete pay suggestions", `delete from suggestions where target_kind = 'pay' and target_id in (select id from pay_sources where account_id = $1)`},
	{"delete transactions", `delete from transactions where account_id = $1`},
	{"delete balances", `delete from account_balances where account_id = $1`},
	{"delete shares", `delete from account_shares where account_id = $1`},
	{"delete details", `delete from account_details where account_id = $1`},
	{"delete confirmed balances", `delete from confirmed_balances where account_id = $1`},
	{"delete promotions", `delete from promotions where account_id = $1`},
	{"delete planned payments", `delete from planned_payments where account_id = $1`},
	{"delete handled dues", `delete from due_handled where account_id = $1`},
	{"delete changed details", `delete from changed_details where account_id = $1`},
	{"delete terms", `delete from due_terms where account_id = $1`},
	{"delete past payoffs", `delete from past_payoffs where account_id = $1`},
	{"delete undone marks", `delete from undone_marks where account_id = $1`},
	{"delete payment states", `delete from payment_states where account_id = $1`},
	{"delete promotion dismissals", `delete from promotion_dismissals where account_id = $1`},
	{"delete escrow", `delete from loan_escrow where account_id = $1`},
	{"delete savings rates", `delete from savings_rates where account_id = $1`},
	{"delete interest pick", `delete from savings_interest where account_id = $1`},
	{"delete connection errors", `delete from connection_errors where account_id = $1`},
	{"delete auto confirm", `delete from auto_confirm where target_kind = 'account' and target_id = $1`},
	{"delete pay sources", `delete from pay_sources where account_id = $1`},
	{"clear moved bills", `update bills set moved_to_account_id = null where moved_to_account_id = $1`},
	{"clear split paying accounts", `update bill_splits set paid_from_account_id = null where paid_from_account_id = $1`},
	{"clear default paying accounts", `update budgets set default_account_id = null where default_account_id = $1`},
	{"clear paid-from accounts", `update account_details set paid_from_account_id = null where paid_from_account_id = $1`},
	{"clear payoff accounts", `update account_details set payoff_account_id = null where payoff_account_id = $1`},
	{"clear payoff accounts of promotions", `update promotions set payoff_account_id = null where payoff_account_id = $1`},
	{"delete deposit dismissals", `delete from deposit_dismissals where account_id = $1`},
	{"delete history", `delete from account_history where account_id = $1`},
}

// RemoveAccount removes an account from myFi. Only the owner can. The account
// row stays as a tombstone, so a later sync does not make it again. Its
// transactions, balances, shares, details, and the rest of its data go. A bill
// or payment link keeps the record of its transaction: date, amount,
// description, and the account's shown name at this moment. The split of a loan's
// or promotion's payment ends: its paid entries stay, with their payments. Savings
// deposits into or from the account end.
func (s *Service) RemoveAccount(ctx context.Context, actor money.PersonID, id int64) error {
	remove := func(tx pgx.Tx, _ Rights) error {
		if err := s.endAccountBill(ctx, tx, actor, id); err != nil {
			return err
		}
		if err := clearPaying(ctx, tx, `select id from bills where paid_from_account_id = $1`, id); err != nil {
			return err
		}
		if err := endDeposits(ctx, tx, &actor, id, nil); err != nil {
			return err
		}
		for _, st := range removeSteps {
			if _, err := tx.Exec(ctx, st.sql, id); err != nil {
				return fmt.Errorf("remove account %d: %s: %w", id, st.what, err)
			}
		}
		if _, err := tx.Exec(ctx, `update accounts set removed_at = $2, bank_site = null, login_link = null where id = $1 and removed_at is null`, id, s.now()); err != nil {
			return fmt.Errorf("remove account %d: mark removed: %w", id, err)
		}
		return nil
	}
	return s.writePaying(ctx, actor, id, RightsOwner, remove)
}
