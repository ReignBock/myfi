package accounts

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// How urgent an Attention is. An
// alert is something that went wrong or a date that passed. A warning is
// anything else that waits on the person.
const (
	LevelAlert   = "alert"
	LevelWarning = "warning"
)

// The Attention kinds of what waits for an answer on another screen.
const (
	KindAttentionDue         = "due"
	KindAttentionDifference  = "difference"
	KindAttentionPredictions = "predictions"
	KindAttentionDetails     = "details"
	KindAttentionLatePay     = "latePay"
	KindAttentionLink        = "link"
	KindAttentionBill        = "bill"
)

// setLevels sets each item's level. A due item brings its own.
func setLevels(items []Attention, today time.Time) {
	for i := range items {
		a := &items[i]
		if a.Level != "" {
			continue
		}
		a.Level = LevelWarning
		switch a.Kind {
		case "error", "disconnected":
			a.Level = LevelAlert
		case KindAttentionPromotion:
			if a.Ended || (a.PayoffOn != nil && a.PayoffOn.Before(today)) {
				a.Level = LevelAlert
			}
		}
	}
}

// waitsForPerson reports whether a past amount due waits on the person: it is
// overdue, or it is a card promotion's payoff only the person can close
// (canMarkHandled in the pages).
func waitsForPerson(d Due, today time.Time) bool {
	return d.Overdue || (d.Payoff && d.PromotionID != nil && !d.Handled && d.DueOn.Before(today))
}

// answers lists what waits for the actor's answer on the accounts they can
// edit, hidden ones left out: per account its missing details, its past
// amounts due, oldest first, and its predictions as one item; then the
// matched charges whose difference has no answer, newest first; then the overdue
// bills (overdueBills). A payoff that one of warnings already names is left out.
func (s *Service) answers(ctx context.Context, q querier, actor money.PersonID, warnings []Attention) ([]Attention, error) {
	today := s.today()
	accts, err := listAccounts(ctx, q, actor, ViewOurs, false, today)
	if err != nil {
		return nil, err
	}
	days, err := financeDaysOf(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	warned := func(d Due) bool {
		for _, w := range warnings {
			if w.Kind == KindAttentionPromotion && *w.AccountID == d.AccountID && money.Same(w.PromotionID, d.PromotionID) {
				return true
			}
		}
		return false
	}
	out := []Attention{}
	names, currencies := map[int64]string{}, map[int64]string{}
	ids := []int64{}
	for _, a := range accts {
		if !a.Rights.atLeast(RightsEdit) {
			continue
		}
		names[a.ID], currencies[a.ID] = a.ShownName(), a.Currency
		ids = append(ids, a.ID)
		if !paymentKind(a.Kind) {
			continue
		}
		item := Attention{AccountID: &a.ID, AccountName: a.ShownName(), At: today}
		det, err := readDetails(ctx, q, a.ID)
		if err != nil {
			return nil, err
		}
		if det == nil {
			item.Kind, item.Message = KindAttentionDetails, "Add this account's details, so myFi knows what is due."
			out = append(out, item)
			continue
		}
		dues, err := dueItems(ctx, q, dueAccountOf(a, s.loc), days, today)
		if err != nil {
			return nil, err
		}
		for _, d := range dues {
			// A shared due date alerts the payer alone (overdueBills).
			if !waitsForPerson(d, today) || (d.Payoff && warned(d)) || d.shared {
				continue
			}
			it := item
			it.Kind, it.At, it.On, it.Name = KindAttentionDue, d.DueOn, &d.DueOn, d.PromotionName
			it.Payoff, it.PromotionID, it.Amount, it.Predicted = d.Payoff, d.PromotionID, max(0, d.Amount-d.Paid), d.Predicted
			it.Currency, it.OverdueSince = a.Currency, d.OverdueSince
			it.Level, it.Message = LevelAlert, "This amount due is overdue."
			if !d.Overdue {
				it.Level, it.Message = LevelWarning, "This payoff date has passed. Check that the promotion is paid off."
			}
			out = append(out, it)
		}
		ps, err := predictionsOf(ctx, q, a.ID, today)
		if err != nil {
			return nil, err
		}
		if len(ps) > 0 {
			item.Kind, item.Count, item.Message = KindAttentionPredictions, len(ps), "Confirm the estimated balances."
			out = append(out, item)
		}
	}
	// The state of a match is derived, so the query only narrows the list.
	rows, err := q.Query(ctx, `select t.id, t.account_id, t.posted_on
		from (select transaction_id, acknowledged_at, amount_answer from expected_matches where expected_cents < 0
			union all
			select l.transaction_id, l.acknowledged_at, l.amount_answer from bill_links l join bill_dues d on d.id = l.bill_due_id
			where not `+sharedDue+`) m
		join transactions t on t.id = m.transaction_id
		where t.account_id = any($1) and (m.acknowledged_at is null or m.amount_answer is null)
		order by t.posted_on desc, t.id desc`, ids)
	if err != nil {
		return nil, fmt.Errorf("list open matches: %w", err)
	}
	open, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attention, error) {
		a := Attention{Kind: KindAttentionDifference, Message: "This charge differs from its expected amount."}
		var tx, acct int64
		var on time.Time
		err := r.Scan(&tx, &acct, &on)
		a.TransactionID, a.AccountID, a.AccountName, a.On, a.At = &tx, &acct, names[acct], &on, on
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("list open matches: %w", err)
	}
	txs := make([]int64, len(open))
	for i, a := range open {
		txs[i] = *a.TransactionID
	}
	matches, err := s.readMatches(ctx, q, actor, txs)
	if err != nil {
		return nil, err
	}
	for _, a := range open {
		if m, ok := matches[*a.TransactionID]; ok && matchOpen(&m) {
			a.Name, a.Amount, a.Expected, a.Currency = m.Description, abs(m.Actual), abs(m.Expected), currencies[*a.AccountID]
			out = append(out, a)
		}
	}
	overdue, err := s.overdueBills(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	return append(out, overdue...), nil
}

// overdueBills lists the overdue due dates of bills that the
// actor is to pay, oldest first. A private one is for its owner and the people who
// can edit the account it is paid from, and a split one for its payer alone. One
// on a hidden account is left out, as everything about that account is. The
// payments of cards, loans and promotions are amounts due, which answers lists,
// but for those a group splits.
func (s *Service) overdueBills(ctx context.Context, q querier, actor money.PersonID) ([]Attention, error) {
	if s.splits == nil {
		return nil, nil
	}
	today := s.today()
	yesterday := today.AddDate(0, 0, -1)
	// Only bills the actor owns, pays or can edit, with a due date that waits: a
	// stored one, or one still to make since the bill was last made.
	rows, err := q.Query(ctx, `select b.id, coalesce(a.hidden, false) from bills b left join accounts a on a.id = b.paid_from_account_id
		where (b.account_id is null or exists (select 1 from bill_splits sp where sp.bill_id = b.id and sp.ended_on is null))
		  and (b.owner_id = $2 or a.owner_id = $2
			or exists (select 1 from account_shares s where s.account_id = a.id and s.person_id = $2 and s.rights = $3)
			or exists (select 1 from bill_splits sp where sp.bill_id = b.id and sp.ended_on is null and sp.payer_id = $2)
			or exists (select 1 from split_entries e join bill_dues d on d.id = e.bill_due_id
				where d.bill_id = b.id and e.deleted_at is null and e.payer_id = $2))
		  and (`+splits.MakesDues+` and b.made_through < $1
			or exists (select 1 from bill_dues d where d.bill_id = b.id and d.due_on <= $1 and `+waiting+`))
		order by b.id`, yesterday, int64(actor), string(RightsEdit))
	if err != nil {
		return nil, fmt.Errorf("list overdue bills: %w", err)
	}
	type row struct {
		id     int64
		hidden bool
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.id, &x.hidden)
		return x, err
	})
	if err != nil {
		return nil, fmt.Errorf("list overdue bills: %w", err)
	}
	out := []Attention{}
	opens := s.billOpener(q, actor)
	for _, x := range list {
		b, sp, r, err := s.readBill(ctx, q, actor, x.id)
		if err != nil {
			return nil, err
		}
		dues, err := bills.Dues(ctx, q, b, today, time.Time{}, yesterday)
		if err != nil {
			return nil, err
		}
		dues = slices.DeleteFunc(dues, func(d bills.Due) bool { return statusOf(d, false, today) != BillOverdue || d.Expected == nil })
		if len(dues) == 0 {
			continue
		}
		entries, err := s.splits.EntriesOf(ctx, q, b.ID)
		if err != nil {
			return nil, err
		}
		currency, err := currencyOf(ctx, q, b, sp)
		if err != nil {
			return nil, err
		}
		paidOn := map[string]money.Cents{}
		if b.AccountID != nil && sp != nil {
			if paidOn, err = s.sharedPaid(ctx, q, *b.AccountID, sp.Payer); err != nil {
				return nil, err
			}
		}
		for _, d := range dues {
			paid := paidOn[d.On.Format(time.DateOnly)]
			if b.AccountID != nil && paid >= *d.Expected {
				continue // the rest is on its way, or nothing is owed
			}
			open, err := opens(ctx, b.ID)
			if err != nil {
				return nil, err
			}
			a := Attention{Kind: KindAttentionBill, Level: LevelAlert, Message: "This bill is overdue.", Name: b.Name, On: &d.On, At: d.On,
				Amount: *d.Expected - paid}
			if open {
				a.BillID, a.ScheduledOn = &b.ID, &d.ScheduledOn
			}
			e, made := entries[d.ID]
			a.Currency = dueCurrency(d, made || sp.Covers(d), currency)
			switch {
			case made:
				if e.Payer != actor {
					continue
				}
				a.Name, a.GroupID, a.EntryID = e.Payee, &e.GroupID, &e.ID
			case sp.Covers(d):
				if sp.Payer != actor {
					continue
				}
				a.GroupID = &sp.GroupID
			default:
				if !r.Edit || seesPart(actor, b, sp) || x.hidden {
					continue
				}
				if a.AccountID, a.AccountName, err = seenPaying(ctx, q, actor, b, nil); err != nil {
					return nil, err
				}
			}
			if a.GroupID != nil {
				// Someone who left the group no longer sees its bills.
				if member, err := inGroup(ctx, q, actor, *a.GroupID); err != nil {
					return nil, err
				} else if !member {
					continue
				}
			}
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b Attention) int { return a.At.Compare(b.At) })
	return out, nil
}

// dayAnswers lists what the current finance day asks the actor and no other
// list holds: pay that has not arrived, and the possible transfers and bill
// payments without a suggestion. Without finance days there is none. complete is false
// when the finance day cannot be worked out: that is logged, and never hides the rest.
func (s *Service) dayAnswers(ctx context.Context, actor money.PersonID) (waiting []Attention, complete bool, err error) {
	if s.splits == nil {
		return nil, true, nil
	}
	fd, err := s.FinanceDay(ctx, actor, nil)
	if err != nil && ctx.Err() == nil {
		s.log.LogAttrs(ctx, slog.LevelError, "the finance day of a person failed",
			slog.Int64("person_id", int64(actor)), slog.Any("error", err))
		return nil, false, nil
	}
	if err != nil || !fd.FinanceDaysSet {
		return nil, true, err
	}
	// A transaction with a suggestion waits there, or was turned down there.
	suggested, err := collectIDs(ctx, s.db, `select distinct transaction_id from suggestions where person_id = $1`, int64(actor))
	if err != nil {
		return nil, true, err
	}
	out := []Attention{}
	for _, p := range fd.Panels {
		panel := "mine"
		if len(p.Members) != 1 || p.Members[0] != actor {
			ids := make([]string, len(p.Members))
			for i, m := range p.Members {
				ids[i] = strconv.FormatInt(int64(m), 10)
			}
			panel = strings.Join(ids, "-")
		}
		names, editable := map[int64]string{}, map[int64]bool{}
		for _, a := range p.Accounts {
			names[a.ID], editable[a.ID] = a.ShownName(), a.Rights.atLeast(RightsEdit)
		}
		for _, l := range p.LatePay {
			if editable[l.Source.AccountID] {
				out = append(out, Attention{Kind: KindAttentionLatePay, AccountID: &l.Source.AccountID, AccountName: names[l.Source.AccountID],
					Name: l.Source.Name, Message: "This pay has not arrived.", On: &l.On, At: l.On, Amount: l.Source.Amount, Currency: usd, Panel: panel})
			}
		}
		link := func(t Transaction, message string) {
			if suggested[t.ID] {
				return
			}
			suggested[t.ID] = true
			out = append(out, Attention{Kind: KindAttentionLink, AccountID: &t.AccountID, AccountName: names[t.AccountID],
				TransactionID: &t.ID, Name: t.Description, Message: message, On: &t.PostedOn, At: t.PostedOn, Amount: abs(t.Amount), Currency: usd, Panel: panel})
		}
		for _, t := range p.PossibleTransfers {
			if !suggested[t.In.ID] {
				link(t.Out, "This may be a transfer between your accounts.")
			}
		}
		for _, b := range p.PossibleBillPayments {
			link(b.Transaction, "This may pay a split bill.")
		}
	}
	return out, true, nil
}

// collectIDs reads a column of IDs as a set.
func collectIDs(ctx context.Context, q querier, sql string, args ...any) (map[int64]bool, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("list ids: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list ids: %w", err)
	}
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
