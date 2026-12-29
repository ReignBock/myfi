package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/budget"
	"github.com/ReignBock/myfi/internal/money"
)

// Panel is a budget panel: the accounts that exactly the same people can see,
// the owner and everyone the account is shared with. Members are those people's
// IDs, sorted, and MemberNames their names in the same order. Mine is the panel
// whose only member is the viewer.
//
// Accounts are the panel's accounts as the viewer sees them, US dollar and not
// hidden only, as in the overview. CanEdit is true when the viewer owns or has
// edit rights on every one of them. SpendingAmount is the amount in effect
// today, nil when none was ever set. DefaultAccountID is the panel's default
// paying account, nil when none is set or it has left the panel. PaySources are
// the pay sources of the panel's accounts.
type Panel struct {
	Members          []money.PersonID
	MemberNames      []string
	Accounts         []Account
	CanEdit          bool
	SpendingAmount   *money.Cents
	DefaultAccountID *int64
	PaySources       []PaySource
}

type amountRecord struct {
	Amount money.Cents `json:"amountCents"`
	FromOn string      `json:"fromOn,omitempty"`
}

type defaultRecord struct {
	DefaultAccountID *int64 `json:"defaultAccountId"`
}

// Panels returns the budget panels the actor can see: Mine first, then the
// shared panels by member count, then by member names. A panel with no accounts
// is not listed.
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
		in, cash := map[int64]bool{}, map[int64]bool{}
		for _, a := range p.Accounts {
			in[a.ID] = true
			cash[a.ID] = a.Kind == KindChecking || a.Kind == KindSavings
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
		// A default that left the panel or is no longer checking or savings is
		// none.
		if def != nil && cash[*def] {
			p.DefaultAccountID = def
		}
		amounts, err := amountsOf(ctx, q, id)
		if err != nil {
			return nil, err
		}
		p.SpendingAmount = amountAt(amounts, today)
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
// latest start on or before it. It is nil when none is.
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

// dated is a spending amount from a day on.
type dated struct {
	from   time.Time
	amount money.Cents
}

// spendingAmounts returns a panel's spending amounts, oldest first. A panel
// without a budgets row has none.
func spendingAmounts(ctx context.Context, q querier, members []money.PersonID) ([]dated, error) {
	id, _, err := budgetOf(ctx, q, members)
	if err != nil || id == 0 {
		return nil, err
	}
	return amountsOf(ctx, q, id)
}

// amountsOf returns the spending amounts of a budgets row, oldest first.
func amountsOf(ctx context.Context, q querier, budgetID int64) ([]dated, error) {
	var out []dated
	err := collect(ctx, q, `select from_on, amount_cents from budget_amounts where budget_id = $1 order by from_on`, budgetID, func(r pgx.Rows) error {
		var d dated
		var amount int64
		err := r.Scan(&d.from, &amount)
		d.amount = money.Cents(amount)
		out = append(out, d)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read spending amounts: %w", err)
	}
	return out, nil
}

// amountAt returns the spending amount in effect on day: the one with the
// latest start on or before it. It is nil when none is. amountOn is the same
// rule in SQL, for writes.
func amountAt(amounts []dated, day time.Time) *money.Cents {
	var out *money.Cents
	for _, a := range amounts {
		if a.from.After(day) {
			break
		}
		v := a.amount
		out = &v
	}
	return out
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

// SetBudget sets a panel's spending amount and default paying account. The
// panel is named by its members; the actor must see it, else ErrNotFound, and
// be able to edit it, else ErrForbidden.
//
// amount is positive or 0; nil leaves the spending amount as it is. A new
// amount applies from the start of the actor's current finance-day period, or
// from today without finance days. It replaces any amount from that day on, so
// the latest change is the one in effect. The amount in effect today changes
// nothing.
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
		// A panel without a row has no amount and no default: clearing the
		// default alone changes nothing, so no row is made.
		if amount == nil && defaultAccount == nil {
			if id, _, err := budgetOf(ctx, tx, set); err != nil || id == 0 {
				return err
			}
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
		// A stored default that left the panel or is no longer checking or
		// savings shows as none, so the change is recorded from what the panel
		// showed. Clearing it records nothing.
		shown := p.DefaultAccountID
		if equalID(shown, defaultAccount) {
			return nil
		}
		return recordBudget(ctx, tx, set, actor, ActionBudgetDefault, defaultRecord{shown}, defaultRecord{defaultAccount})
	})
}

// setAmount stores a panel's new spending amount from the start of the
// actor's current period, as SetBudget describes, and records it.
func setAmount(ctx context.Context, tx pgx.Tx, actor money.PersonID, set []money.PersonID, id int64, amount money.Cents, today time.Time) error {
	// The amount in effect today, resent with a default-only change, changes
	// nothing. Rewriting it from this actor's period start would replace an
	// amount another member set from a later one.
	shown, err := amountOn(ctx, tx, id, today)
	if err != nil {
		return err
	}
	if shown != nil && *shown == amount {
		return nil
	}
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

// MaxBudgetHistoryLimit is the most entries BudgetHistory returns in one
// call.
const MaxBudgetHistoryLimit = 100

// checkHistoryPage checks the paging of BudgetHistory and IncomeHistory.
func checkHistoryPage(before int64, limit int) error {
	if before < 0 {
		return &ValidationError{Field: "before", Message: "The before value cannot be negative."}
	}
	if limit < 1 || limit > MaxBudgetHistoryLimit {
		return &ValidationError{Field: "limit", Message: "The limit must be from 1 to 100."}
	}
	return nil
}

// BudgetHistory returns a panel's history, newest first. Changes to its pay
// sources are in IncomeHistory. The panel is named
// by its members. The actor may read their own Mine panel's history and that
// of any panel they see now; any other set is ErrNotFound. before and limit
// page as in ProfileHistory.
func (s *Service) BudgetHistory(ctx context.Context, actor money.PersonID, members []money.PersonID, before int64, limit int) ([]HistoryEntry, error) {
	set, err := membersSet(members)
	if err != nil {
		return nil, err
	}
	if err := checkHistoryPage(before, limit); err != nil {
		return nil, err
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
			where b.members = $1 and ($2 = 0 or h.id < $2) and h.action <> all($4)
			order by h.id desc limit $3`, memberIDs(set), before, limit, incomeActions)
		if err != nil {
			return fmt.Errorf("list budget history: %w", err)
		}
		if out, err = scanHistory(rows, out); err != nil {
			return err
		}
		for i := range out {
			if err := inDollarsOnly(&out[i].Before, &out[i].After); err != nil {
				return err
			}
		}
		return s.hideHistoryDetails(ctx, tx, actor, out)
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
