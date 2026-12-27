package accounts

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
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
// matched charges whose difference has no answer, newest first. A payoff that
// one of warnings already names is left out.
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
			if w.Kind == KindAttentionPromotion && *w.AccountID == d.AccountID && sameID(w.PromotionID, d.PromotionID) {
				return true
			}
		}
		return false
	}
	out := []Attention{}
	names := map[int64]string{}
	ids := []int64{}
	for _, a := range accts {
		if !a.Rights.atLeast(RightsEdit) {
			continue
		}
		names[a.ID] = a.ShownName()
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
			if !waitsForPerson(d, today) || (d.Payoff && warned(d)) {
				continue
			}
			it := item
			it.Kind, it.At, it.On, it.Name = KindAttentionDue, d.DueOn, &d.DueOn, d.PromotionName
			it.Payoff, it.PromotionID, it.Amount, it.Predicted = d.Payoff, d.PromotionID, max(0, d.Amount-d.Paid), d.Predicted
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
			a.Name, a.Amount, a.Expected = m.Description, abs(m.Actual), abs(m.Expected)
			out = append(out, a)
		}
	}
	return out, nil
}

// dayAnswers lists what the current finance day asks the actor and no other
// list holds: pay that has not arrived, and the possible transfers and bill
// payments without a suggestion. Without finance days there is none.
func (s *Service) dayAnswers(ctx context.Context, actor money.PersonID) ([]Attention, error) {
	if s.splits == nil {
		return nil, nil
	}
	fd, err := s.FinanceDay(ctx, actor, nil)
	if err != nil || !fd.FinanceDaysSet {
		return nil, err
	}
	// A transaction with a suggestion waits there, or was turned down there.
	suggested, err := collectIDs(ctx, s.db, `select distinct transaction_id from suggestions where person_id = $1`, int64(actor))
	if err != nil {
		return nil, err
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
					Name: l.Source.Name, Message: "This pay has not arrived.", On: &l.On, At: l.On, Amount: l.Source.Amount, Panel: panel})
			}
		}
		link := func(t Transaction, message string) {
			if suggested[t.ID] {
				return
			}
			suggested[t.ID] = true
			out = append(out, Attention{Kind: KindAttentionLink, AccountID: &t.AccountID, AccountName: names[t.AccountID],
				TransactionID: &t.ID, Name: t.Description, Message: message, On: &t.PostedOn, At: t.PostedOn, Amount: abs(t.Amount), Panel: panel})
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
	return out, nil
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
