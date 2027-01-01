package accounts

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/splits"
)

// Accept makes the link a suggestion proposes, through the same rules as
// LinkToDue, LinkPayment and LinkTransfer; for an expected transaction it
// makes a match, not automatic. A bank record linked as a payment is paired with the typed
// one it can be (acceptTyped). Only the person it was made for can accept it,
// with edit rights on the account: anyone else gets ErrNotFound. The
// transaction's suggestions all go, for everyone. For a bill with an auto-confirm
// switch or a card, loan or promotion the person's streak goes up by one. A
// transaction or a due date linked meanwhile, or a payment or transfer that is between
// two currencies now, gives a ConflictError, and the suggestion goes.
func (s *Service) Accept(ctx context.Context, actor money.PersonID, suggestionID int64) error {
	if actor <= 0 {
		return ErrNotFound
	}
	var txID, target int64
	var kind string
	err := s.db.QueryRow(ctx, `select transaction_id, target_kind, target_id from suggestions
		where id = $1 and person_id = $2 and state = 'open'`, suggestionID, int64(actor)).Scan(&txID, &kind, &target)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read suggestion: %w", err)
	}
	acct, err := accountOfTransaction(ctx, s.db, txID)
	if err != nil {
		return err
	}
	if ok, err := canEdit(ctx, s.db, actor, acct); err != nil || !ok {
		if err != nil {
			return err
		}
		return ErrNotFound
	}
	var typedOn int64
	err = fromBills(pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		l, err := linksOf(ctx, tx, txID)
		if err != nil {
			return err
		}
		if l == (links{payment: true}) && (kind == TargetExpected || kind == TargetTransfer) {
			typedOn, err = acceptTyped(ctx, tx, actor, txID, acct, kind, target)
			return err
		}
		if l.any() {
			return &ConflictError{Reason: reasonLinked}
		}
		var key *autoKey
		switch kind {
		case TargetBill:
			p, err := s.lockDue(ctx, tx, &actor, target)
			if err != nil {
				return err
			}
			var paid bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from bill_links where bill_due_id = $1)`, target).Scan(&paid); err != nil {
				return fmt.Errorf("read the links of due date %d: %w", target, err)
			}
			if paid {
				return &ConflictError{Reason: reasonGone}
			}
			if err := s.linkToDueTx(ctx, tx, &actor, txID, acct, target, false); err != nil {
				return err
			}
			if p.repeats() {
				key = &autoKey{AutoBill, p.bill.ID}
			}
		case TargetPayment:
			err := s.linkPaymentTx(ctx, tx, actor, txID, acct, target, nil, false)
			if v := (*ValidationError)(nil); errors.As(err, &v) && v.Field == arrivedField {
				// The accounts no longer have the same currency.
				return &ConflictError{Reason: reasonGone}
			}
			if err != nil {
				return err
			}
			key = &autoKey{AutoAccount, target}
		case TargetTransfer:
			in, err := accountOfTransaction(ctx, tx, target)
			if errors.Is(err, ErrNotFound) {
				return &ConflictError{Reason: reasonGone}
			}
			if err != nil {
				return err
			}
			if err := linkTransferTx(ctx, tx, actor, txID, acct, target, in); err != nil {
				return err
			}
			if err := oneCurrency(ctx, tx, acct, in); err != nil {
				return err
			}
		case TargetExpected:
			if err := s.matchExpected(ctx, tx, actor, txID, acct, target, false); err != nil {
				return err
			}
		case TargetPay:
			if err := lockForEdit(ctx, tx, actor, acct); err != nil {
				return err
			}
			t, err := linkable(ctx, tx, txID, acct, "transactionId")
			if err != nil {
				return err
			}
			claims, err := payClaimsOf(ctx, tx, t)
			if err != nil {
				return err
			}
			d := nearestPay(ofSource(claims, target), t.PostedOn)
			if d == nil {
				return &ConflictError{Reason: reasonGone}
			}
			if err := matchPay(ctx, tx, &actor, txID, acct, target, d.on); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown suggestion kind %q", kind)
		}
		if err := clearSuggestions(ctx, tx, txID); err != nil {
			return err
		}
		if key == nil {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into auto_confirm (person_id, target_kind, target_id, streak) values ($1, $2, $3, 1)
			on conflict (person_id, target_kind, target_id) do update set streak = auto_confirm.streak + 1`,
			int64(actor), key.kind, key.id); err != nil {
			return fmt.Errorf("count the streak: %w", err)
		}
		return nil
	}))
	var c *ConflictError
	if errors.As(err, &c) && (c.Reason == reasonLinked || c.Reason == reasonGone) {
		if _, derr := s.db.Exec(ctx, `delete from suggestions where id = $1`, suggestionID); derr != nil {
			return errors.Join(err, fmt.Errorf("remove suggestion: %w", derr))
		}
	}
	if err != nil {
		return err
	}
	if typedOn != 0 {
		// The account now counts the payment once.
		s.followSplitsQuietly(ctx, ofAccounts, []int64{acct, typedOn})
	}
	if kind == TargetPayment {
		// Several typed payments can be this one.
		s.suggestQuietly(ctx, txID)
	}
	return nil
}

// oneCurrency refuses a suggested transfer between accounts that no longer
// have the same currency. The caller holds the locks of both, and rolls its link back.
func oneCurrency(ctx context.Context, tx pgx.Tx, a, b int64) error {
	one, err := sameCurrency(ctx, tx, a, b)
	if err == nil && !one {
		return &ConflictError{Reason: reasonGone}
	}
	return err
}

// matchedRecord is what an expected transaction's match records.
type matchedRecord struct {
	TransactionID int64   `json:"transactionId"`
	NextOn        *string `json:"nextOn,omitempty"`
}

// commentedRecord is what a comment or a rejected suggestion records: the
// transaction, never the comment text.
type commentedRecord struct {
	TransactionID int64  `json:"transactionId"`
	Description   string `json:"description"`
}

// autoConfirmRecord is what an auto-confirm change records. The bill and its
// name show in the group's history; an account's own history leaves them out. The
// bill is under recurringBillId, the name that older rows have too.
type autoConfirmRecord struct {
	On     bool   `json:"on"`
	BillID int64  `json:"recurringBillId,omitempty"`
	Payee  string `json:"payee,omitempty"`
}

// matchExpected matches txID, a real transaction of acct, to expID, an expected
// transaction of the same account. The match keeps what the expected
// transaction was; then a one-off one goes and a repeating one moves to its
// next date. The real transaction becomes a budget bill, so budgeting counts it
// as a bill, not as spending. Its suggestions go, and the match is recorded.
// When expID is the other side of a manually added transaction, txID is linked to that
// one instead (arrived). For another amount that takes a person who can edit the account
// of that one: from anyone else the match only names it. Automatic allows only this link,
// of the exact amount: myFi matches nothing else by itself, so it is errNotAutomatic.
func (s *Service) matchExpected(ctx context.Context, tx pgx.Tx, actor money.PersonID, txID, acct, expID int64, automatic bool) error {
	// The match can become a payment into the account of the manually added side.
	if half, err := halfOf(ctx, tx, expID); err != nil {
		return err
	} else if half != nil {
		if err := lockAccountBills(ctx, tx, half.AccountID); err != nil {
			return err
		}
		if err := lockAccounts(ctx, tx, acct, half.AccountID); err != nil {
			return err
		}
	}
	if err := lockForEdit(ctx, tx, actor, acct); err != nil {
		return err
	}
	t, err := linkable(ctx, tx, txID, acct, "transactionId")
	if err != nil {
		return err
	}
	l, err := linksOf(ctx, tx, txID)
	if err != nil {
		return err
	}
	if l.any() {
		return &ConflictError{Reason: reasonLinked}
	}
	e, err := scanTransaction(tx.QueryRow(ctx, `select `+transactionColumns+` from transactions
		where id = $1 and account_id = $2 and source = 'expected'`, expID, acct))
	if errors.Is(err, pgx.ErrNoRows) {
		return &ConflictError{Reason: reasonGone}
	}
	if err != nil {
		return fmt.Errorf("read expected transaction: %w", err)
	}
	if (e.Amount < 0) != (t.Amount < 0) {
		return &ValidationError{Field: "targetId", Message: "Money in matches money in, and money out matches money out."}
	}
	half, err := halfOf(ctx, tx, expID)
	if err != nil {
		return err
	}
	if half != nil {
		one, err := sameCurrency(ctx, tx, acct, half.AccountID)
		if err != nil {
			return err
		}
		links := one && t.Amount == -half.Amount
		if !links && !automatic {
			if links, err = canEdit(ctx, tx, actor, half.AccountID); err != nil {
				return err
			}
		}
		if links {
			return s.arrived(ctx, tx, actor, t, *half, automatic)
		}
	}
	if automatic {
		// Another amount than the manually added side is for a person to answer.
		return errNotAutomatic
	}
	// A one-off expected transaction is deleted below, so only a repeating
	// one is named.
	var expectedID *int64
	if e.Repeat != RepeatNone {
		expectedID = &e.ID
	}
	var otherSide *int64
	if half != nil {
		otherSide = &half.ID
	}
	if _, err := tx.Exec(ctx, `insert into expected_matches (transaction_id, account_id, expected_id, description, expected_on,
			expected_cents, repeat, repeat_anchor, automatic, matched_by, other_side_id)
		values ($1, $2, $3, $4, $5, $6, $7, $8, false, $9, $10)`, txID, acct, expectedID, e.Description, e.PostedOn,
		int64(e.Amount), e.Repeat, e.RepeatAnchor, int64(actor), otherSide); err != nil {
		return fmt.Errorf("store match: %w", err)
	}
	next, err := closeExpected(ctx, tx, e)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update transactions set budget_bill = true where id = $1`, txID); err != nil {
		return fmt.Errorf("mark the budget bill: %w", err)
	}
	if err := clearSuggestions(ctx, tx, txID); err != nil {
		return err
	}
	return record(ctx, tx, acct, &actor, ActionExpectedMatched, e.record(), matchedRecord{TransactionID: txID, NextOn: dateString(next)})
}

// Reject turns a suggestion down. It never comes back, and the person's
// streak for its split bill or account starts again from 0; the switch
// stays as it was. Only the person it was made for, with edit rights on the
// account, can reject it: anyone else gets ErrNotFound.
func (s *Service) Reject(ctx context.Context, actor money.PersonID, suggestionID int64) error {
	if actor <= 0 {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var txID, target int64
		var kind string
		err := tx.QueryRow(ctx, `select transaction_id, target_kind, target_id from suggestions
			where id = $1 and person_id = $2 and state = 'open' for update`, suggestionID, int64(actor)).Scan(&txID, &kind, &target)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read suggestion: %w", err)
		}
		acct, err := accountOfTransaction(ctx, tx, txID)
		if err != nil {
			return err
		}
		if ok, err := canEdit(ctx, tx, actor, acct); err != nil || !ok {
			if err != nil {
				return err
			}
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `update suggestions set state = 'rejected' where id = $1`, suggestionID); err != nil {
			return fmt.Errorf("reject suggestion: %w", err)
		}
		var desc string
		if err := tx.QueryRow(ctx, `select description from transactions where id = $1`, txID).Scan(&desc); err != nil {
			return fmt.Errorf("read transaction: %w", err)
		}
		if err := record(ctx, tx, acct, &actor, ActionSuggestionRejected, nil, commentedRecord{TransactionID: txID, Description: desc}); err != nil {
			return err
		}
		var key *autoKey
		switch kind {
		case TargetBill:
			var gone *ConflictError
			bill, err := billOfDue(ctx, tx, target)
			if errors.As(err, &gone) {
				return nil
			}
			if err != nil {
				return err
			}
			b, sp, _, err := s.readBill(ctx, tx, actor, bill)
			if err != nil {
				return err
			}
			p, err := s.readDue(ctx, tx, nil, b, sp, target)
			if err != nil {
				return err
			}
			if p.repeats() {
				key = &autoKey{AutoBill, bill}
			}
		case TargetPayment:
			key = &autoKey{AutoAccount, target}
		}
		if key == nil {
			return nil
		}
		if _, err := tx.Exec(ctx, `insert into auto_confirm (person_id, target_kind, target_id, streak) values ($1, $2, $3, 0)
			on conflict (person_id, target_kind, target_id) do update set streak = 0`, int64(actor), key.kind, key.id); err != nil {
			return fmt.Errorf("reset the streak: %w", err)
		}
		return nil
	})
}

// SetAutoConfirm turns the actor's auto-confirm switch for a split bill that repeats
// (kind "bill") or a card, loan or promotion (kind "account") on or
// off. Turning it on needs a streak of three: a ConflictError before then.
// Turning it off is always allowed and keeps the streak. A bill
// needs membership of its group; an account needs edit rights on it.
func (s *Service) SetAutoConfirm(ctx context.Context, actor money.PersonID, targetKind string, targetID int64, on bool) error {
	if err := checkAutoTarget(ctx, s.db, actor, targetKind, targetID); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var streak int
		var was bool
		err := tx.QueryRow(ctx, `select streak, "on" from auto_confirm where person_id = $1 and target_kind = $2 and target_id = $3 for update`,
			int64(actor), targetKind, targetID).Scan(&streak, &was)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read auto-confirm: %w", err)
		}
		if on && streak < autoStreak {
			return &ConflictError{Reason: reasonNotYet}
		}
		if _, err := tx.Exec(ctx, `insert into auto_confirm (person_id, target_kind, target_id, "on") values ($1, $2, $3, $4)
			on conflict (person_id, target_kind, target_id) do update set "on" = excluded."on"`,
			int64(actor), targetKind, targetID, on); err != nil {
			return fmt.Errorf("set auto-confirm: %w", err)
		}
		if was == on {
			return nil
		}
		before, after := autoConfirmRecord{On: was}, autoConfirmRecord{On: on}
		if targetKind == AutoAccount {
			return record(ctx, tx, targetID, &actor, ActionAutoConfirmSet, before, after)
		}
		var group int64
		var payee string
		if err := tx.QueryRow(ctx, `select sp.group_id, b.name from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
			where b.id = $1`, targetID).Scan(&group, &payee); err != nil {
			return fmt.Errorf("read bill: %w", err)
		}
		before.BillID, before.Payee = targetID, payee
		after.BillID, after.Payee = targetID, payee
		return recordGroup(ctx, tx, group, actor, splits.KindAutoConfirmSet, before, after)
	})
}

// AutoConfirmOf returns the actor's auto-confirm switch for a target, with
// the rights SetAutoConfirm needs.
func (s *Service) AutoConfirmOf(ctx context.Context, actor money.PersonID, targetKind string, targetID int64) (AutoConfirm, error) {
	if err := checkAutoTarget(ctx, s.db, actor, targetKind, targetID); err != nil {
		return AutoConfirm{}, err
	}
	var a AutoConfirm
	err := s.db.QueryRow(ctx, `select "on", streak from auto_confirm where person_id = $1 and target_kind = $2 and target_id = $3`,
		int64(actor), targetKind, targetID).Scan(&a.On, &a.Streak)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return AutoConfirm{}, fmt.Errorf("read auto-confirm: %w", err)
	}
	a.Offered = a.On || a.Streak >= autoStreak
	return a, nil
}

// checkAutoTarget checks that the actor may have a switch for the target: a
// member of the group that splits a repeating bill, or an editor of a card, loan or
// promotion. A target the actor cannot see is ErrNotFound; an account they
// can only view is ErrForbidden.
func checkAutoTarget(ctx context.Context, q querier, actor money.PersonID, kind string, id int64) error {
	if err := requirePerson(ctx, q, actor); err != nil {
		return err
	}
	switch kind {
	case AutoBill:
		var member bool
		err := q.QueryRow(ctx, `select exists (select 1 from group_members m
			where m.group_id = sp.group_id and m.person_id = $2)
			from bills b join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
			where b.id = $1 and b.repeat <> 'never' and b.account_id is null`, id, int64(actor)).Scan(&member)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !member {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read bill: %w", err)
		}
		return nil
	case AutoAccount:
		have, err := rightsOn(ctx, q, actor, id)
		if err != nil {
			return err
		}
		if err := need(have, RightsEdit); err != nil {
			return err
		}
		var k string
		if err := q.QueryRow(ctx, `select kind from accounts where id = $1`, id).Scan(&k); err != nil {
			return fmt.Errorf("read account: %w", err)
		}
		if !paymentKind(k) {
			return &ValidationError{Field: "targetId", Message: "Auto-confirm is for a card, loan, or promotion."}
		}
		return nil
	}
	return &ValidationError{Field: "targetKind", Message: "Auto-confirm is for a split bill that repeats, or an account."}
}
