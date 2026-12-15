package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
)

// Panel is a budget panel (plan decision B1): the accounts that exactly the
// same people can see, the owner and everyone the account is shared with.
// Members are those people's IDs, sorted, and MemberNames their names in the
// same order. Mine is the panel whose only member is the viewer.
//
// Accounts are the panel's accounts as the viewer sees them, US dollar and
// not hidden only, as in the overview. CanEdit is true when the viewer owns or
// has edit rights on every one of them (B2). SpendingAmount is the amount in
// effect today (B3), nil when none was ever set. DefaultAccountID is the
// panel's default paying account, nil when none is set or it has left the
// panel. PaySources are the pay sources of the panel's accounts.
type Panel struct {
	Members          []money.PersonID
	MemberNames      []string
	Accounts         []Account
	CanEdit          bool
	SpendingAmount   *money.Cents
	DefaultAccountID *int64
	PaySources       []PaySource
}

// PaySource is pay that arrives in a checking or savings account on a
// schedule (plan decision B4). Schedule is weekly, biweekly, semimonthly or
// monthly. Day1 is the day of the month for monthly and semimonthly pay and
// Day2 the second day of semimonthly pay, Day1 before Day2; unused days are
// 0. StoppedOn, when set, is the first day without pay. Amount is positive.
type PaySource struct {
	ID         int64
	AccountID  int64
	Name       string
	Amount     money.Cents
	Schedule   string
	Day1, Day2 int
	StartOn    time.Time
	StoppedOn  *time.Time
}

// PayDates returns the schedule the pay source pays on.
func (p PaySource) PayDates() budget.Schedule {
	return budget.Schedule{Kind: p.Schedule, Day1: p.Day1, Day2: p.Day2, Start: p.StartOn, Stop: p.StoppedOn}
}

// PaySourceInput adds or changes a pay source. Its fields are those of
// PaySource. Semimonthly days may come in either order.
type PaySourceInput struct {
	Name       string
	Amount     money.Cents
	Schedule   string
	Day1, Day2 int
	StartOn    time.Time
	StoppedOn  *time.Time
}

func (in PaySourceInput) validate() (PaySourceInput, error) {
	bad := func(field, msg string) (PaySourceInput, error) {
		return PaySourceInput{}, &ValidationError{Field: field, Message: msg}
	}
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > maxName {
		return bad("name", "A name is 1 to 60 characters.")
	}
	if in.Amount < 1 || in.Amount > money.MaxBillCents {
		return bad("amountCents", "Enter an amount from $0.01 to $999,999,999.99.")
	}
	validDay := func(d int) bool { return d >= 1 && d <= 31 }
	switch in.Schedule {
	case budget.Weekly, budget.Biweekly:
		if in.Day1 != 0 {
			return bad("day1", "Pay every week or every two weeks takes no day of the month.")
		}
		if in.Day2 != 0 {
			return bad("day2", "Pay every week or every two weeks takes no day of the month.")
		}
	case budget.Monthly:
		if !validDay(in.Day1) {
			return bad("day1", "Choose a day from 1 to 31.")
		}
		if in.Day2 != 0 {
			return bad("day2", "Monthly pay takes one day.")
		}
	case budget.Semimonthly:
		if !validDay(in.Day1) {
			return bad("day1", "Choose a day from 1 to 31.")
		}
		if !validDay(in.Day2) || in.Day2 == in.Day1 {
			return bad("day2", "Choose a second, different day from 1 to 31.")
		}
		in.Day1, in.Day2 = min(in.Day1, in.Day2), max(in.Day1, in.Day2)
	default:
		return bad("schedule", "Choose weekly, biweekly, semimonthly, or monthly.")
	}
	if in.StartOn.IsZero() {
		return bad("startOn", "Enter the first pay date.")
	}
	in.StartOn = dateOf(in.StartOn)
	in.StoppedOn = dateOfPtr(in.StoppedOn)
	if in.StoppedOn != nil && !in.StoppedOn.After(in.StartOn) {
		return bad("stoppedOn", "The stop date comes after the start date.")
	}
	return in, nil
}

// payRecord is a pay source as budget history stores it.
type payRecord struct {
	ID        int64       `json:"id"`
	AccountID int64       `json:"accountId"`
	Name      string      `json:"name"`
	Amount    money.Cents `json:"amountCents"`
	Schedule  string      `json:"schedule"`
	Day1      int         `json:"day1,omitempty"`
	Day2      int         `json:"day2,omitempty"`
	StartOn   string      `json:"startOn"`
	StoppedOn *string     `json:"stoppedOn,omitempty"`
}

func (p PaySource) record() payRecord {
	return payRecord{p.ID, p.AccountID, p.Name, p.Amount, p.Schedule, p.Day1, p.Day2, p.StartOn.Format("2006-01-02"), dateString(p.StoppedOn)}
}

type amountRecord struct {
	Amount money.Cents `json:"amountCents"`
	FromOn string      `json:"fromOn,omitempty"`
}

type defaultRecord struct {
	DefaultAccountID *int64 `json:"defaultAccountId"`
}

type paidFromRecord struct {
	RecurringBillID int64 `json:"recurringBillId"`
	AccountID       int64 `json:"accountId"`
}

// Panels returns the budget panels the actor can see: Mine first, then the
// shared panels by member count, then by member names (plan decision B15).
// A panel with no accounts is not listed.
func (s *Service) Panels(ctx context.Context, actor money.PersonID) ([]Panel, error) {
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	var out []Panel
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		out, err = panelsOf(ctx, tx, actor, s.today())
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// panelsOf builds the actor's panels as Panels returns them.
func panelsOf(ctx context.Context, q querier, actor money.PersonID, today time.Time) ([]Panel, error) {
	all, err := listAccounts(ctx, q, actor, ViewOurs, false, today)
	if err != nil {
		return nil, err
	}
	var accts []Account
	var ids []int64
	for _, a := range all {
		if a.Currency == usd {
			accts = append(accts, a)
			ids = append(ids, a.ID)
		}
	}
	members := map[int64][]money.PersonID{}
	for _, a := range accts {
		members[a.ID] = []money.PersonID{a.OwnerID}
	}
	err = collect(ctx, q, `select account_id, person_id from account_shares where account_id = any($1)`, ids, func(r pgx.Rows) error {
		var acct, person int64
		if err := r.Scan(&acct, &person); err != nil {
			return err
		}
		members[acct] = append(members[acct], money.PersonID(person))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read shares: %w", err)
	}
	var panels []Panel
	byKey := map[string]int{}
	var people []int64
	for _, a := range accts {
		m := members[a.ID]
		slices.Sort(m)
		key := fmt.Sprint(m)
		i, ok := byKey[key]
		if !ok {
			i = len(panels)
			byKey[key] = i
			panels = append(panels, Panel{Members: m, CanEdit: true, PaySources: []PaySource{}})
			for _, p := range m {
				people = append(people, int64(p))
			}
		}
		panels[i].Accounts = append(panels[i].Accounts, a)
		panels[i].CanEdit = panels[i].CanEdit && a.Rights.atLeast(RightsEdit)
	}
	names := map[money.PersonID]string{}
	err = collect(ctx, q, `select id, display_name from people where id = any($1)`, people, func(r pgx.Rows) error {
		var id int64
		var name string
		if err := r.Scan(&id, &name); err != nil {
			return err
		}
		names[money.PersonID(id)] = name
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read member names: %w", err)
	}
	pays, err := paySourcesOf(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	for i := range panels {
		p := &panels[i]
		for _, m := range p.Members {
			p.MemberNames = append(p.MemberNames, names[m])
		}
		in := map[int64]bool{}
		for _, a := range p.Accounts {
			in[a.ID] = true
		}
		for _, ps := range pays {
			if in[ps.AccountID] {
				p.PaySources = append(p.PaySources, ps)
			}
		}
		id, def, err := budgetOf(ctx, q, p.Members)
		if err != nil {
			return nil, err
		}
		if id == 0 {
			continue
		}
		if def != nil && in[*def] {
			p.DefaultAccountID = def
		}
		if p.SpendingAmount, err = amountOn(ctx, q, id, today); err != nil {
			return nil, err
		}
	}
	mine := func(p Panel) bool { return len(p.Members) == 1 && p.Members[0] == actor }
	slices.SortFunc(panels, func(a, b Panel) int {
		if mine(a) != mine(b) {
			if mine(a) {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(len(a.Members), len(b.Members)); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(strings.Join(a.MemberNames, ", ")), strings.ToLower(strings.Join(b.MemberNames, ", "))); c != 0 {
			return c
		}
		return slices.Compare(a.Members, b.Members)
	})
	if panels == nil {
		panels = []Panel{}
	}
	return panels, nil
}

// paySourcesOf returns the pay sources of the given accounts, by name.
func paySourcesOf(ctx context.Context, q querier, accountIDs []int64) ([]PaySource, error) {
	rows, err := q.Query(ctx, `select `+payColumns+` from pay_sources where account_id = any($1) order by lower(name), id`, accountIDs)
	if err != nil {
		return nil, fmt.Errorf("list pay sources: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PaySource, error) { return scanPaySource(r) })
	if err != nil {
		return nil, fmt.Errorf("list pay sources: %w", err)
	}
	return out, nil
}

const payColumns = `id, account_id, name, amount_cents, schedule, coalesce(day1, 0), coalesce(day2, 0), start_on, stopped_on`

func scanPaySource(row pgx.Row) (PaySource, error) {
	var p PaySource
	var amount int64
	err := row.Scan(&p.ID, &p.AccountID, &p.Name, &amount, &p.Schedule, &p.Day1, &p.Day2, &p.StartOn, &p.StoppedOn)
	p.Amount = money.Cents(amount)
	return p, err
}

// budgetOf returns the budgets row of a member set and its default paying
// account. The ID is 0 when the set has no row.
func budgetOf(ctx context.Context, q querier, members []money.PersonID) (int64, *int64, error) {
	var id int64
	var def *int64
	err := q.QueryRow(ctx, `select id, default_account_id from budgets where members = $1`, memberIDs(members)).Scan(&id, &def)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, fmt.Errorf("read budget: %w", err)
	}
	return id, def, nil
}

// ensureBudget returns the budgets row of a member set, creating it when it
// has none, and locks it.
func ensureBudget(ctx context.Context, tx pgx.Tx, members []money.PersonID) (int64, error) {
	m := memberIDs(members)
	if _, err := tx.Exec(ctx, `insert into budgets (members) values ($1) on conflict (members) do nothing`, m); err != nil {
		return 0, fmt.Errorf("create budget: %w", err)
	}
	var id int64
	if err := tx.QueryRow(ctx, `select id from budgets where members = $1 for update`, m).Scan(&id); err != nil {
		return 0, fmt.Errorf("lock budget: %w", err)
	}
	return id, nil
}

// amountOn returns the spending amount in effect on a day: the one with the
// latest start on or before it (plan decision B3). It is nil when none is.
func amountOn(ctx context.Context, q querier, budgetID int64, on time.Time) (*money.Cents, error) {
	var c int64
	err := q.QueryRow(ctx, `select amount_cents from budget_amounts where budget_id = $1 and from_on <= $2
		order by from_on desc limit 1`, budgetID, on).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read spending amount: %w", err)
	}
	v := money.Cents(c)
	return &v, nil
}

func memberIDs(members []money.PersonID) []int64 {
	out := make([]int64, len(members))
	for i, m := range members {
		out[i] = int64(m)
	}
	return out
}

// membersSet sorts members and drops repeats. An empty set is a
// ValidationError.
func membersSet(members []money.PersonID) ([]money.PersonID, error) {
	m := slices.Clone(members)
	slices.Sort(m)
	m = slices.Compact(m)
	if len(m) == 0 {
		return nil, &ValidationError{Field: "members", Message: "Choose the panel's people."}
	}
	return m, nil
}

// membersOfAccount returns the people who can see an account, sorted: its
// owner and everyone it is shared with. They name the account's panel.
func membersOfAccount(ctx context.Context, q querier, accountID int64) ([]money.PersonID, error) {
	var out []money.PersonID
	err := collect(ctx, q, `select owner_id from accounts where id = $1
		union select person_id from account_shares where account_id = $1`, accountID, func(r pgx.Rows) error {
		var id int64
		if err := r.Scan(&id); err != nil {
			return err
		}
		out = append(out, money.PersonID(id))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the members of account %d: %w", accountID, err)
	}
	slices.Sort(out)
	return out, nil
}

// checkPaidFrom checks that an account can pay something for actor (plan
// decision B7): a checking or savings account the actor can edit. Anything
// else, an account they cannot see included, is a ValidationError on field.
func checkPaidFrom(ctx context.Context, q querier, actor money.PersonID, accountID int64, field string) error {
	bad := &ValidationError{Field: field, Message: "Choose a checking or savings account you can edit."}
	have, err := rightsOn(ctx, q, actor, accountID)
	if errors.Is(err, ErrNotFound) {
		return bad
	}
	if err != nil {
		return err
	}
	if !have.atLeast(RightsEdit) {
		return bad
	}
	var kind string
	if err := q.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
		return fmt.Errorf("read account %d: %w", accountID, err)
	}
	if kind != KindChecking && kind != KindSavings {
		return bad
	}
	return nil
}

// SetBudget sets a panel's spending amount and default paying account. The
// panel is named by its members; the actor must see it, else ErrNotFound,
// and be able to edit it (plan decision B2), else ErrForbidden.
//
// amount is positive or 0; nil leaves the spending amount as it is. A new
// amount applies from the start of the actor's current finance-day period, or
// from today without finance days (B3). It replaces any amount from that day
// on, so the latest change is the one in effect.
//
// defaultAccount is a checking or savings account in the panel; nil means
// none. Each change records its B13 action in the panel's history.
func (s *Service) SetBudget(ctx context.Context, actor money.PersonID, members []money.PersonID, amount *money.Cents, defaultAccount *int64) error {
	set, err := membersSet(members)
	if err != nil {
		return err
	}
	if amount != nil && (*amount < 0 || *amount > money.MaxBillCents) {
		return &ValidationError{Field: "spendingAmountCents", Message: "Enter an amount from $0 to $999,999,999.99."}
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		today := s.today()
		panels, err := panelsOf(ctx, tx, actor, today)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(panels, func(p Panel) bool { return slices.Equal(p.Members, set) })
		if i < 0 {
			return ErrNotFound
		}
		p := panels[i]
		if !p.CanEdit {
			return ErrForbidden
		}
		if defaultAccount != nil && !slices.ContainsFunc(p.Accounts, func(a Account) bool {
			return a.ID == *defaultAccount && (a.Kind == KindChecking || a.Kind == KindSavings)
		}) {
			return &ValidationError{Field: "defaultAccountId", Message: "Choose a checking or savings account in this panel."}
		}
		id, err := ensureBudget(ctx, tx, set)
		if err != nil {
			return err
		}
		if amount != nil {
			if err := setAmount(ctx, tx, actor, set, id, *amount, today); err != nil {
				return err
			}
		}
		var cur *int64
		if err := tx.QueryRow(ctx, `select default_account_id from budgets where id = $1`, id).Scan(&cur); err != nil {
			return fmt.Errorf("read default account: %w", err)
		}
		if equalID(cur, defaultAccount) {
			return nil
		}
		if _, err := tx.Exec(ctx, `update budgets set default_account_id = $2 where id = $1`, id, defaultAccount); err != nil {
			return fmt.Errorf("set default account: %w", err)
		}
		// A stored default that left the panel shows as none, so the change
		// is recorded from what the panel showed. Clearing it records nothing.
		shown := cur
		if cur != nil && !slices.ContainsFunc(p.Accounts, func(a Account) bool { return a.ID == *cur }) {
			shown = nil
		}
		if equalID(shown, defaultAccount) {
			return nil
		}
		return recordBudget(ctx, tx, set, actor, ActionBudgetDefault, defaultRecord{shown}, defaultRecord{defaultAccount})
	})
}

// setAmount stores a panel's new spending amount from the start of the
// actor's current period, as SetBudget describes, and records it.
func setAmount(ctx context.Context, tx pgx.Tx, actor money.PersonID, set []money.PersonID, id int64, amount money.Cents, today time.Time) error {
	days, err := financeDaysOf(ctx, tx, actor)
	if err != nil {
		return err
	}
	from := today
	if p, ok := budget.PeriodOf(today, days); ok {
		from = p.Start
	}
	at, err := amountOn(ctx, tx, id, from)
	if err != nil {
		return err
	}
	var later bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from budget_amounts where budget_id = $1 and from_on > $2)`, id, from).Scan(&later); err != nil {
		return fmt.Errorf("read spending amounts: %w", err)
	}
	if at != nil && *at == amount && !later {
		return nil
	}
	shown, err := amountOn(ctx, tx, id, today)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from budget_amounts where budget_id = $1 and from_on > $2`, id, from); err != nil {
		return fmt.Errorf("replace later spending amounts: %w", err)
	}
	if _, err := tx.Exec(ctx, `insert into budget_amounts (budget_id, from_on, amount_cents) values ($1, $2, $3)
		on conflict (budget_id, from_on) do update set amount_cents = excluded.amount_cents`, id, from, int64(amount)); err != nil {
		return fmt.Errorf("store spending amount: %w", err)
	}
	var before any
	if shown != nil {
		before = amountRecord{Amount: *shown}
	}
	return recordBudget(ctx, tx, set, actor, ActionBudgetAmount, before, amountRecord{amount, from.Format("2006-01-02")})
}

func equalID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// AddPaySource adds a pay source to a checking or savings account. It needs
// edit rights on the account, and records pay.added in the history of the
// account's panel.
func (s *Service) AddPaySource(ctx context.Context, actor money.PersonID, accountID int64, in PaySourceInput) (PaySource, error) {
	var out PaySource
	err := s.writeAccount(ctx, actor, accountID, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		v, err := in.validate()
		if err != nil {
			return err
		}
		var kind string
		if err := tx.QueryRow(ctx, `select kind from accounts where id = $1`, accountID).Scan(&kind); err != nil {
			return fmt.Errorf("read account %d: %w", accountID, err)
		}
		if kind != KindChecking && kind != KindSavings {
			return &ValidationError{Field: "accountId", Message: "Pay arrives in a checking or savings account."}
		}
		out, err = scanPaySource(tx.QueryRow(ctx, `insert into pay_sources (account_id, name, amount_cents, schedule, day1, day2, start_on, stopped_on)
			values ($1, $2, $3, $4, nullif($5, 0), nullif($6, 0), $7, $8) returning `+payColumns,
			accountID, v.Name, int64(v.Amount), v.Schedule, v.Day1, v.Day2, v.StartOn, v.StoppedOn))
		if err != nil {
			return fmt.Errorf("add pay source: %w", err)
		}
		return recordPay(ctx, tx, actor, accountID, ActionPayAdded, nil, &out)
	})
	if err != nil {
		return PaySource{}, err
	}
	return out, nil
}

// UpdatePaySource changes a pay source. It stays in its account. It needs
// edit rights on the account. A change records pay.updated; the same values
// record nothing.
func (s *Service) UpdatePaySource(ctx context.Context, actor money.PersonID, id int64, in PaySourceInput) (PaySource, error) {
	var out PaySource
	err := s.writePay(ctx, actor, id, func(tx pgx.Tx, cur PaySource) error {
		v, err := in.validate()
		if err != nil {
			return err
		}
		out = PaySource{ID: cur.ID, AccountID: cur.AccountID, Name: v.Name, Amount: v.Amount, Schedule: v.Schedule,
			Day1: v.Day1, Day2: v.Day2, StartOn: v.StartOn, StoppedOn: v.StoppedOn}
		if reflect.DeepEqual(out.record(), cur.record()) {
			out = cur
			return nil
		}
		out, err = scanPaySource(tx.QueryRow(ctx, `update pay_sources set name = $2, amount_cents = $3, schedule = $4,
				day1 = nullif($5, 0), day2 = nullif($6, 0), start_on = $7, stopped_on = $8
			where id = $1 returning `+payColumns, id, v.Name, int64(v.Amount), v.Schedule, v.Day1, v.Day2, v.StartOn, v.StoppedOn))
		if err != nil {
			return fmt.Errorf("change pay source: %w", err)
		}
		return recordPay(ctx, tx, actor, cur.AccountID, ActionPayUpdated, &cur, &out)
	})
	if err != nil {
		return PaySource{}, err
	}
	return out, nil
}

// RemovePaySource removes a pay source. It needs edit rights on the account,
// and records pay.removed.
func (s *Service) RemovePaySource(ctx context.Context, actor money.PersonID, id int64) error {
	return s.writePay(ctx, actor, id, func(tx pgx.Tx, cur PaySource) error {
		if _, err := tx.Exec(ctx, `delete from pay_sources where id = $1`, id); err != nil {
			return fmt.Errorf("remove pay source: %w", err)
		}
		return recordPay(ctx, tx, actor, cur.AccountID, ActionPayRemoved, &cur, nil)
	})
}

// writePay runs fn on a pay source holding its account's lock, after checking
// edit rights there. A missing pay source, or one the actor cannot see, is
// ErrNotFound.
func (s *Service) writePay(ctx context.Context, actor money.PersonID, id int64, fn func(tx pgx.Tx, cur PaySource) error) error {
	var acct int64
	err := s.db.QueryRow(ctx, `select account_id from pay_sources where id = $1`, id).Scan(&acct)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find pay source %d: %w", id, err)
	}
	return s.writeAccount(ctx, actor, acct, RightsEdit, func(tx pgx.Tx, _ Rights) error {
		cur, err := scanPaySource(tx.QueryRow(ctx, `select `+payColumns+` from pay_sources where id = $1 and account_id = $2`, id, acct))
		if errors.Is(err, pgx.ErrNoRows) {
			// It went while we waited for the lock.
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read pay source %d: %w", id, err)
		}
		return fn(tx, cur)
	})
}

// recordPay records a pay source change in the history of the panel its
// account is in now.
func recordPay(ctx context.Context, tx pgx.Tx, actor money.PersonID, accountID int64, action string, before, after *PaySource) error {
	set, err := membersOfAccount(ctx, tx, accountID)
	if err != nil {
		return err
	}
	var b, a any
	if before != nil {
		b = before.record()
	}
	if after != nil {
		a = after.record()
	}
	return recordBudget(ctx, tx, set, actor, action, b, a)
}

// SetRecurringPaidFrom picks the account the actor pays a recurring bill
// from (plan decision B7), or clears the pick when accountID is nil. Only
// the bill's payer can: another member of its group gets ErrForbidden,
// anyone else ErrNotFound. The account must be checking or savings that the
// actor can edit. The change records recurring.paidfrom in the history of
// the panel of each account involved; each record names only that panel's
// account.
func (s *Service) SetRecurringPaidFrom(ctx context.Context, actor money.PersonID, recurringID int64, accountID *int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		var payer, group int64
		err := tx.QueryRow(ctx, `select payer_id, group_id from recurring_bills where id = $1 for update`, recurringID).Scan(&payer, &group)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read recurring bill %d: %w", recurringID, err)
		}
		var member bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from group_members where group_id = $1 and person_id = $2)`,
			group, int64(actor)).Scan(&member); err != nil {
			return fmt.Errorf("check group member: %w", err)
		}
		if !member {
			return ErrNotFound
		}
		if payer != int64(actor) {
			return ErrForbidden
		}
		if accountID != nil {
			if err := checkPaidFrom(ctx, tx, actor, *accountID, "accountId"); err != nil {
				return err
			}
		}
		var cur *int64
		err = tx.QueryRow(ctx, `select account_id from recurring_paid_from where recurring_bill_id = $1 and person_id = $2`,
			recurringID, int64(actor)).Scan(&cur)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the paying account: %w", err)
		}
		if equalID(cur, accountID) {
			return nil
		}
		if accountID == nil {
			_, err = tx.Exec(ctx, `delete from recurring_paid_from where recurring_bill_id = $1 and person_id = $2`, recurringID, int64(actor))
		} else {
			_, err = tx.Exec(ctx, `insert into recurring_paid_from (recurring_bill_id, person_id, account_id) values ($1, $2, $3)
				on conflict (recurring_bill_id, person_id) do update set account_id = excluded.account_id`, recurringID, int64(actor), *accountID)
		}
		if err != nil {
			return fmt.Errorf("store the paying account: %w", err)
		}
		return recordPaidFrom(ctx, tx, actor, recurringID, cur, accountID)
	})
}

// recordPaidFrom records a recurring bill's change of paying account from
// old to new. Accounts in one panel give one record with both; accounts in
// two panels give each panel a record with only its own account.
func recordPaidFrom(ctx context.Context, tx pgx.Tx, actor money.PersonID, recurringID int64, oldID, newID *int64) error {
	rec := func(id *int64) any {
		if id == nil {
			return nil
		}
		return paidFromRecord{recurringID, *id}
	}
	var oldSet, newSet []money.PersonID
	var err error
	if oldID != nil {
		if oldSet, err = membersOfAccount(ctx, tx, *oldID); err != nil {
			return err
		}
	}
	if newID != nil {
		if newSet, err = membersOfAccount(ctx, tx, *newID); err != nil {
			return err
		}
	}
	if oldID != nil && newID != nil && slices.Equal(oldSet, newSet) {
		return recordBudget(ctx, tx, newSet, actor, ActionRecurringPaidFrom, rec(oldID), rec(newID))
	}
	if oldID != nil {
		if err := recordBudget(ctx, tx, oldSet, actor, ActionRecurringPaidFrom, rec(oldID), nil); err != nil {
			return err
		}
	}
	if newID != nil {
		return recordBudget(ctx, tx, newSet, actor, ActionRecurringPaidFrom, nil, rec(newID))
	}
	return nil
}

// MaxBudgetHistoryLimit is the most entries BudgetHistory returns in one
// call.
const MaxBudgetHistoryLimit = 100

// BudgetHistory returns a panel's history, newest first. The panel is named
// by its members. The actor may read their own Mine panel's history and that
// of any panel they see now; any other set is ErrNotFound. before and limit
// page as in ProfileHistory.
func (s *Service) BudgetHistory(ctx context.Context, actor money.PersonID, members []money.PersonID, before int64, limit int) ([]HistoryEntry, error) {
	set, err := membersSet(members)
	if err != nil {
		return nil, err
	}
	if before < 0 {
		return nil, &ValidationError{Field: "before", Message: "The before value cannot be negative."}
	}
	if limit < 1 || limit > MaxBudgetHistoryLimit {
		return nil, &ValidationError{Field: "limit", Message: "The limit must be from 1 to 100."}
	}
	if err := requirePerson(ctx, s.db, actor); err != nil {
		return nil, err
	}
	out := []HistoryEntry{}
	err = s.snapshot(ctx, func(tx pgx.Tx) error {
		if !slices.Equal(set, []money.PersonID{actor}) {
			panels, err := panelsOf(ctx, tx, actor, s.today())
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(panels, func(p Panel) bool { return slices.Equal(p.Members, set) }) {
				return ErrNotFound
			}
		}
		rows, err := tx.Query(ctx, `select h.id, h.at, h.actor_id, coalesce(p.display_name, ''), h.action, h.via_ai, h.before, h.after
			from budget_history h join budgets b on b.id = h.budget_id left join people p on p.id = h.actor_id
			where b.members = $1 and ($2 = 0 or h.id < $2)
			order by h.id desc limit $3`, memberIDs(set), before, limit)
		if err != nil {
			return fmt.Errorf("list budget history: %w", err)
		}
		if out, err = scanHistory(rows, out); err != nil {
			return err
		}
		return hideHistoryDetails(ctx, tx, actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// scanHistory appends the history rows to out: id, at, actor_id, actor name,
// action, via_ai, before and after.
func scanHistory(rows pgx.Rows, out []HistoryEntry) ([]HistoryEntry, error) {
	defer rows.Close()
	for rows.Next() {
		var e HistoryEntry
		var actorID *int64
		if err := rows.Scan(&e.ID, &e.At, &actorID, &e.ActorName, &e.Action, &e.ViaAI, &e.Before, &e.After); err != nil {
			return nil, fmt.Errorf("scan history: %w", err)
		}
		if actorID != nil {
			id := money.PersonID(*actorID)
			e.ActorID = &id
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list history: %w", err)
	}
	return out, nil
}
