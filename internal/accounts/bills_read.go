package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// BillStatus says whether a due date is paid.
type BillStatus string

// The statuses of a due date. Closed is Paid another way.
const (
	BillNotPaid BillStatus = "notPaid"
	BillOverdue BillStatus = "overdue"
	BillPaid    BillStatus = "paid"
	BillClosed  BillStatus = "closed"
)

// KindBill is the kind of a bill a person entered.
const KindBill = "bill"

// BillDue is one due date of a bill as one person sees it. A link keeps its
// TransactionID only when they can edit that transaction's account. On a due date
// of an account's payment that nobody shares, a link has the part of the payment
// that counts there.
type BillDue struct {
	bills.Due
	Status BillStatus
	Links  []splits.BillLink
	Entry  *splits.Entry // nil when not split
	// Settled says that the month of Entry is settled.
	Settled bool
	// Currency is what its amounts are in: US dollars when a group shares it, also
	// after the split ended, else the bill's currency. A paid one keeps what it was
	// paid in.
	Currency string
	// AmountDue is the account's amount due that this is, for a due date of an
	// account's payment that nobody shares. Two of one card can have the same date.
	AmountDue *Due
	Payoff    bool // of a promotion
	// PaymentNumber is set on a payment of a card that counts toward no due date: 1, 2 and
	// so on for those of one day. Its dates are the day it was paid. See aloneOnCard.
	PaymentNumber int
	Left          money.Cents // to pay, 0 once it is paid
	Can           DueActions
	// People are those that Entry names. Only UpdateDue fills them in: a BillView has
	// those of all its due dates.
	People []splits.Member

	listed bool // among the amounts due of its account
	moved  bool // Due.Moved, for the payment of an account
	// movable is Due.Movable, for the payment of an account.
	movable bool
}

// PaidAmount returns what a paid due date cost: what was paid, else what it
// expected. It is nil when nobody knows, as for one Paid another way.
func (d BillDue) PaidAmount() *money.Cents {
	if d.Actual == nil && d.Status == BillPaid {
		return d.Expected
	}
	return d.Actual
}

// DueActions is what a person can change on a due date: Change covers its date,
// amounts and comment, and Percentages those of its entry. Handle is Paid another
// way, or its undo: with UpdateDue, and with MarkHandled and UnmarkHandled for the
// payment of an account. See canHandle.
//
// Percentages covers the bill type of its entry too, and Payer who paid it, which
// a linked transaction decides. Remove takes the due date out of the bill:
// RemoveDue.
type DueActions struct{ Change, Percentages, Payer, Handle, Remove bool }

// left returns what is left to pay of the due date, from every link.
func (d BillDue) left() money.Cents {
	if d.Expected == nil || d.Status != BillNotPaid && d.Status != BillOverdue {
		return 0
	}
	left := *d.Expected
	for _, l := range d.Links {
		left -= abs(l.Amount)
	}
	return max(0, left)
}

// BillActions is what a person can do with a bill now: BillRights and the state
// of the bill together. Change is for the bill itself, and PickPaidFrom for the
// account it is paid from. AutoConfirm says that the person has a switch for it,
// which AutoConfirmOf reads.
type BillActions struct {
	Change, PickPaidFrom, Stop, Delete, Split, EndSplit, MoveToAccount, AutoConfirm, History bool
}

// BillView is a bill as one person sees it. PaidFrom is the account it is paid
// from now: the payer's pick while a group splits it. It is nil for someone who
// cannot see that account. Next is the oldest due date not paid yet, nil when
// there is none, Last the newest one that is paid or Paid another way, nil when
// there is none, and OverdueCount how many are overdue. Overdue is what is left to
// pay of those, and LeftThisMonth of every one due by the end of this month. People
// are those that Split and the entries name, and MoveTo the accounts that
// MoveBillToAccount takes for the bill, which only GetBill fills in. Every amount
// is in Currency, except those of a due date in another, which is a shared one of a
// split that ended: SharedOverdue and SharedLeft are what is left of these, in US
// dollars. Past says that nothing is left to pay of a bill that is stopped
// or due once. OwnerName names the owner, whose default paying account pays the
// bill without PaidFrom, for someone else who can pick that account.
//
// Someone who does not own the bill sees of a split one only what the split
// covers: Schedule.First is then the first date it covers. A due date with an
// entry of a group they are not in is left out. The comment of a due date with an
// entry is only for the owner and the entry's group.
//
// With Rights.Anonymous the bill has only its ID, amount and account, and the
// name Split bill, and its due dates have only their dates, amounts and status.
type BillView struct {
	bills.Bill
	Kind     string // "bill", "loan", "card", "promotion"
	Currency string
	// Place is where the Bills screen has the bill, and LastDue its last due date.
	Place        BillPlace
	LastDue      *time.Time
	PaidFromName string
	Split        *splits.Split
	GroupName    string
	OwnerName    string
	Next         *BillDue
	OverdueCount int
	Overdue      money.Cents
	// LeftThisMonth includes Overdue.
	LeftThisMonth             money.Cents
	SharedOverdue, SharedLeft money.Cents
	// DueCurrencies are those of the due dates that a transaction can still pay.
	DueCurrencies []string
	Rights        BillRights
	Can           BillActions
	People        []splits.Member
	MoveTo        []Account
}

// BillPlace is the part of the Bills screen that has a bill.
type BillPlace string

// The places of a bill. One that is stopped or due once leaves Upcoming when nothing is left
// to pay. A stopped one is then with the stopped bills. Any other is in Paid while that has
// the month of its last due date, and with the older bills after that. So is a stopped one
// for someone who sees it without its name and schedule.
const (
	PlaceUpcoming BillPlace = "upcoming"
	PlacePaid     BillPlace = "paid"
	PlaceStopped  BillPlace = "stopped"
	PlaceOlder    BillPlace = "older"
)

// placeOf returns the place of the bill b that v shows.
func placeOf(b bills.Bill, v BillView, today time.Time) BillPlace {
	switch {
	case v.Next != nil || b.Schedule.StoppedOn == nil && b.Schedule.Repeat != bills.Never:
		return PlaceUpcoming
	case b.Schedule.StoppedOn != nil && !v.Rights.Anonymous:
		return PlaceStopped
	case v.LastDue != nil && months.Of(*v.LastDue).Before(firstPaidMonth(today)):
		return PlaceOlder
	}
	return PlacePaid
}

// ListBills returns the bills the actor can see, by the date of the oldest due
// date not paid yet, then those with none left to pay, by name. A bill that does
// not repeat, or that is only in Paid, is not in the list once it has no due date left
// that the actor sees; GetBill still reads it.
func (s *Service) ListBills(ctx context.Context, actor money.PersonID) ([]BillView, error) {
	if s.splits == nil {
		return nil, errNoSplits
	}
	out := []BillView{}
	err := s.snapshot(ctx, func(tx pgx.Tx) error {
		if err := requirePerson(ctx, tx, actor); err != nil {
			return err
		}
		return s.visibleBills(ctx, tx, actor, func(b bills.Bill, v BillView, dues []BillDue) error {
			if len(dues) > 0 || b.Schedule.Repeat != bills.Never && v.Place != PlacePaid {
				out = append(out, v)
			}
			return nil
		})
	})
	if err != nil {
		return nil, fromBills(err)
	}
	slices.SortStableFunc(out, func(a, b BillView) int {
		if (a.Next == nil) != (b.Next == nil) {
			if a.Next == nil {
				return 1
			}
			return -1
		}
		if a.Next != nil {
			if c := a.Next.On.Compare(b.Next.On); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// visibleBills calls fn with every bill that the actor can see, by ID: the bill b, and
// the view and the due dates that GetBill returns, without the accounts it can move to.
func (s *Service) visibleBills(ctx context.Context, tx pgx.Tx, actor money.PersonID, fn func(b bills.Bill, v BillView, dues []BillDue) error) error {
	var ids []int64
	if err := collect(ctx, tx, `select b.id from bills b
		left join bill_splits sp on sp.bill_id = b.id and sp.ended_on is null
		left join accounts a on a.id = case when sp.id is null then b.paid_from_account_id else sp.paid_from_account_id end
		where b.owner_id = $1 or a.owner_id = $1
		  or exists (select 1 from group_members m where m.group_id = sp.group_id and m.person_id = $1)
		  or exists (select 1 from account_shares s where s.account_id in (a.id, b.account_id) and s.person_id = $1)
		order by b.id`, int64(actor), func(r pgx.Rows) error {
		var id int64
		err := r.Scan(&id)
		ids = append(ids, id)
		return err
	}); err != nil {
		return fmt.Errorf("list bills: %w", err)
	}
	for _, id := range ids {
		b, sp, r, err := s.readBill(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if !r.See {
			continue
		}
		v, dues, err := s.billView(ctx, tx, actor, b, sp, r)
		if err != nil {
			return err
		}
		if err := fn(b, v, dues); err != nil {
			return err
		}
	}
	return nil
}

// GetBill returns a bill the actor can see and its due dates, oldest first:
// every one so far, and the next. A member of the group that splits it, who
// does not own it, sees those the split covers, except one with an entry of a
// group they are not in. Someone who sees the bill without names sees every one
// the split covers. The bill of an account's payment has its account's amounts
// due: see accountDues. A bill the actor cannot see is ErrNotFound.
func (s *Service) GetBill(ctx context.Context, actor money.PersonID, id int64) (BillView, []BillDue, error) {
	if s.splits == nil {
		return BillView{}, nil, errNoSplits
	}
	var v BillView
	var dues []BillDue
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		if v, dues, err = s.viewBill(ctx, tx, actor, id); err != nil {
			return err
		}
		if v.Can.MoveToAccount {
			if v.MoveTo, err = s.moveTargets(ctx, tx, actor, v.Split != nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return BillView{}, nil, fromBills(err)
	}
	return v, dues, nil
}

// peopleOf returns the people that a bill's split and entries name, as a person
// sees them.
func peopleOf(ctx context.Context, q querier, v BillView, dues []BillDue) ([]splits.Member, error) {
	var ids []money.PersonID
	add := func(payer money.PersonID, portions []money.Portion) {
		ids = append(ids, payer)
		for _, p := range portions {
			ids = append(ids, p.Person)
		}
	}
	if v.Split != nil {
		add(v.Split.Payer, v.Split.Portions)
	}
	for _, d := range dues {
		if d.Entry != nil {
			add(d.Entry.Payer, d.Entry.Portions)
		}
	}
	return splits.LoadPeople(ctx, q, ids)
}

// EntryTarget is what a split entry opens for one person: the bill it is a due
// date of, or for a transaction split alone that transaction and its account. All
// are nil when they cannot see it, or see the bill without names. ScheduledOn is
// the due date, with BillID.
type EntryTarget struct {
	BillID, TransactionID, AccountID *int64
	ScheduledOn                      *time.Time
}

// EntryTargets returns what each of the split entries, named by their IDs, opens
// for the actor. One that opens nothing is not in the answer.
func (s *Service) EntryTargets(ctx context.Context, actor money.PersonID, entries []int64) (map[int64]EntryTarget, error) {
	var out map[int64]EntryTarget
	err := s.snapshot(ctx, func(tx pgx.Tx) (err error) {
		out, err = s.entryTargets(ctx, tx, actor, entries, s.billOpener(tx, actor))
		return err
	})
	return out, err
}

func (s *Service) entryTargets(ctx context.Context, q querier, actor money.PersonID, entries []int64, opens billOpener) (map[int64]EntryTarget, error) {
	type row struct {
		entry          int64
		bill, tx, acct *int64
		on             *time.Time
	}
	var rows []row
	if err := collect(ctx, q, `select e.id, d.bill_id, t.id, t.account_id, d.scheduled_on from split_entries e
		left join bill_dues d on d.id = e.bill_due_id
		left join bill_links l on l.entry_id = e.id left join transactions t on t.id = l.transaction_id
		where e.id = any($1) order by e.id`, entries, func(r pgx.Rows) error {
		var x row
		err := r.Scan(&x.entry, &x.bill, &x.tx, &x.acct, &x.on)
		rows = append(rows, x)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read what split entries open: %w", err)
	}
	out := make(map[int64]EntryTarget, len(rows))
	for _, x := range rows {
		switch {
		case x.bill != nil:
			if ok, err := opens(ctx, *x.bill); err != nil {
				return nil, err
			} else if ok {
				out[x.entry] = EntryTarget{BillID: x.bill, ScheduledOn: x.on}
			}
		case x.acct != nil:
			if _, err := rightsOn(ctx, q, actor, *x.acct); err == nil {
				out[x.entry] = EntryTarget{TransactionID: x.tx, AccountID: x.acct}
			} else if !errors.Is(err, ErrNotFound) {
				return nil, err
			}
		}
	}
	return out, nil
}

// billOpener reports whether one person can open a bill: see it, and with its
// name.
type billOpener func(ctx context.Context, bill int64) (bool, error)

// billOpener returns a billOpener for the actor that reads each bill once.
func (s *Service) billOpener(q querier, actor money.PersonID) billOpener {
	known := map[int64]bool{}
	return func(ctx context.Context, bill int64) (bool, error) {
		if ok, read := known[bill]; read {
			return ok, nil
		}
		_, _, r, err := s.readBill(ctx, q, actor, bill)
		if err != nil && !errors.Is(err, bills.ErrNotFound) {
			return false, err
		}
		known[bill] = r.See && !r.Anonymous
		return known[bill], nil
	}
}

// readBill reads a bill, its running split and the actor's rights on it.
func (s *Service) readBill(ctx context.Context, q querier, actor money.PersonID, id int64) (bills.Bill, *splits.Split, BillRights, error) {
	b, err := bills.Load(ctx, q, id)
	if err != nil {
		return bills.Bill{}, nil, BillRights{}, err
	}
	sp, err := splits.SplitOf(ctx, q, id)
	if err != nil {
		return bills.Bill{}, nil, BillRights{}, err
	}
	r, err := s.billRights(ctx, q, actor, b, sp)
	return b, sp, r, err
}

// viewBill is GetBill in a transaction.
func (s *Service) viewBill(ctx context.Context, q querier, actor money.PersonID, id int64) (BillView, []BillDue, error) {
	b, sp, r, err := s.readBill(ctx, q, actor, id)
	if err != nil {
		return BillView{}, nil, err
	}
	if !r.See {
		return BillView{}, nil, ErrNotFound
	}
	return s.billView(ctx, q, actor, b, sp, r)
}

// seenPaying returns the account a bill is paid from and its shown name, or nil
// when there is none or the actor cannot see it. A split's account that can no
// longer pay for its payer is none, as placeBills reads it.
func seenPaying(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (*int64, string, error) {
	id := payingAccount(b, sp)
	if id == nil {
		return nil, "", nil
	}
	var payer *int64 // of a split
	if sp != nil {
		payer = (*int64)(&sp.Payer)
	}
	var name string
	var seen bool
	if err := q.QueryRow(ctx, `select coalesce(a.display_name, a.name), a.removed_at is null and (a.owner_id = $2 or (not a.hidden
			and exists (select 1 from account_shares s where s.account_id = a.id and s.person_id = $2)))
			and ($3::bigint is null or `+usablePaying("$3::bigint")+`)
		from accounts a where a.id = $1`, *id, int64(actor), payer).Scan(&name, &seen); err != nil {
		return nil, "", fmt.Errorf("read the paying account: %w", err)
	}
	if !seen {
		return nil, "", nil
	}
	return id, name, nil
}

// billView returns the bill b and its due dates as the actor, with rights r,
// sees them.
func (s *Service) billView(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, r BillRights) (
	BillView, []BillDue, error) {
	var since time.Time
	var held []int64
	var err error
	if b.AccountID != nil {
		return s.accountView(ctx, q, actor, b, sp, r)
	}
	if seesPart(actor, b, sp) {
		since = sp.FromOn
		hidden := func() ([]int64, error) { return hiddenDues(ctx, q, actor, b, sp) }
		if r.Anonymous {
			hidden = func() ([]int64, error) { return splits.PrivateDues(ctx, q, *sp) }
		}
		if held, err = hidden(); err != nil {
			return BillView{}, nil, err
		}
	}
	dues, err := bills.AllDues(ctx, q, b, s.today(), since, held)
	if err != nil {
		return BillView{}, nil, err
	}
	list := make([]BillDue, 0, len(dues))
	linked, err := splits.DueLinks(ctx, q, b.ID)
	if err != nil {
		return BillView{}, nil, err
	}
	for _, d := range dues {
		list = append(list, BillDue{Due: d, Status: statusOf(d, len(linked[d.ID]) > 0, s.today()), Links: linked[d.ID]})
	}
	v := BillView{Bill: b, Kind: KindBill, Rights: r}
	if v.Currency, err = currencyOf(ctx, q, b, sp); err != nil {
		return BillView{}, nil, err
	}
	if seesPart(actor, b, sp) && !r.Anonymous {
		if v.Schedule.First, err = s.firstSeen(ctx, q, actor, b, sp); err != nil {
			return BillView{}, nil, err
		}
		v.Schedule.From, v.MadeThrough = nil, nil
	}
	if v.Can, err = s.enteredActions(ctx, q, actor, b, sp, r); err != nil {
		return BillView{}, nil, err
	}
	if v.Can.PickPaidFrom && sp == nil && actor != b.Owner {
		owner, err := splits.LoadPeople(ctx, q, []money.PersonID{b.Owner})
		if err != nil {
			return BillView{}, nil, err
		}
		if len(owner) == 1 {
			v.OwnerName = owner[0].Name
		}
	}
	return s.fillView(ctx, q, actor, b, sp, v, list)
}

// currencyOf returns what the amounts of the bill b are in: US dollars while a
// group splits it, else the currency of its account, or without one its own. It is
// bills.CurrencySQL for a bill that may not be saved yet.
func currencyOf(ctx context.Context, q querier, b bills.Bill, sp *splits.Split) (string, error) {
	id := b.PaidFrom
	switch {
	case b.AccountID != nil:
		id = b.AccountID
	case sp != nil || id == nil && b.Currency == "":
		return usd, nil
	case id == nil:
		return b.Currency, nil
	}
	a, err := readLinkAccount(ctx, q, *id)
	return a.currency, err
}

// dueCurrency returns what the amounts of a due date are in: US dollars when a
// group shares it, else its own currency, or that of its bill.
func dueCurrency(d bills.Due, shared bool, ofBill string) string {
	switch {
	case shared:
		return usd
	case d.Currency != "":
		return d.Currency
	}
	return ofBill
}

// hiddenDues returns the stored due dates from the start of the bill's split sp on
// that the actor does not see: the owner's alone, and those with an entry of a
// group they are not in.
func hiddenDues(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) ([]int64, error) {
	if !seesPart(actor, b, sp) {
		return nil, nil
	}
	private, err := splits.PrivateDues(ctx, q, *sp)
	if err != nil {
		return nil, err
	}
	held, err := splits.HeldDues(ctx, q, actor, b.ID)
	return append(private, held...), err
}

// commonActions returns what the actor, with rights r, can do with any bill.
func (s *Service) commonActions(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, r BillRights) (BillActions, error) {
	can := BillActions{EndSplit: sp != nil && r.EditSplit, PickPaidFrom: sp != nil && r.EditSplit && sp.Payer == actor, History: r.See && !r.Anonymous}
	var err error
	if r.EditSplit {
		if can.Split, err = s.canSplit(ctx, q, actor, b, sp); err != nil {
			return BillActions{}, err
		}
	}
	kind, id := AutoBill, b.ID
	if b.AccountID != nil {
		kind, id = AutoAccount, *b.AccountID
	}
	err = checkAutoTarget(ctx, q, actor, kind, id)
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrForbidden) {
		return BillActions{}, err
	}
	can.AutoConfirm = err == nil
	return can, nil
}

// enteredActions returns what the actor, with rights r, can do with the bill b
// that a person entered.
func (s *Service) enteredActions(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, r BillRights) (BillActions, error) {
	can, err := s.commonActions(ctx, q, actor, b, sp, r)
	if err != nil {
		return BillActions{}, err
	}
	runs := b.Schedule.StoppedOn == nil
	can.Change = r.Edit && runs
	can.PickPaidFrom = can.PickPaidFrom || sp == nil && can.Change
	can.Stop = r.End && (runs || b.Schedule.StoppedOn.After(s.today()))
	can.MoveToAccount = checkMove(b, sp, r) == nil
	if r.End {
		refused, err := whyKept(ctx, q, actor, b, sp)
		if err != nil {
			return BillActions{}, err
		}
		can.Delete = refused == ""
	}
	return can, nil
}

// accountView is billView for the bill of an account's payment. Someone who does
// not see the account, in the group that splits its payment, sees the due dates
// the split covers and nothing of the account but its name.
func (s *Service) accountView(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, r BillRights) (
	BillView, []BillDue, error) {
	dues, err := s.accountDues(ctx, q, actor, b, sp)
	if err != nil {
		return BillView{}, nil, err
	}
	have, err := rightsOn(ctx, q, actor, *b.AccountID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return BillView{}, nil, err
	}
	sees := err == nil
	v := BillView{Bill: b, Rights: r}
	acct, err := readLinkAccount(ctx, q, *b.AccountID)
	if err != nil {
		return BillView{}, nil, err
	}
	v.Kind, v.Currency = acct.kind, acct.currency
	if v.Can, err = s.commonActions(ctx, q, actor, b, sp, r); err != nil {
		return BillView{}, nil, err
	}
	if v.Bill, err = s.withFirst(ctx, q, v.Bill); err != nil {
		return BillView{}, nil, err
	}
	v.MadeThrough = nil
	if !sees && sp != nil {
		v.AccountID, v.Schedule.First = nil, sp.FromOn
		held, err := splits.HeldDues(ctx, q, actor, b.ID)
		if err != nil {
			return BillView{}, nil, err
		}
		dues = slices.DeleteFunc(dues, func(d BillDue) bool {
			return d.ScheduledOn.Before(sp.FromOn) || d.Unshared || !r.Anonymous && d.ID != 0 && slices.Contains(held, d.ID)
		})
		for i := range dues {
			dues[i].AmountDue = nil
		}
	}
	links, err := splits.DueLinks(ctx, q, b.ID)
	if err != nil {
		return BillView{}, nil, err
	}
	var terms dueTerms
	if have.atLeast(RightsEdit) {
		if terms, err = s.readDueTerms(ctx, q, *b.AccountID); err != nil {
			return BillView{}, nil, err
		}
	}
	for i := range dues {
		if dues[i].ID != 0 {
			dues[i].Links = append(links[dues[i].ID], dues[i].Links...)
		}
		dues[i].Can.Handle = have.atLeast(RightsEdit) && s.canHandle(terms, dues[i])
		if v.Expected == nil && (dues[i].Status == BillOverdue || dues[i].Status == BillNotPaid) {
			v.Expected = dues[i].Expected
		}
	}
	return s.fillView(ctx, q, actor, b, sp, v, dues)
}

// canHandle reports whether to offer Paid another way on the due date d of an
// account with the terms t, or its undo on one marked so, but not in a month that a bill
// that moved here still has. It is stricter than
// MarkHandled, which takes a paid date too: the payment would then count nowhere.
// A paid one is offered in two cases, once it is past: when its payment then counts for
// another due date, and for a payoff inside a card. A card payment goes to the oldest due
// date first, so it may have been meant for the card.
func (s *Service) canHandle(t dueTerms, d BillDue) bool {
	if d.Status == BillClosed {
		return !d.moved
	}
	item := DueItem{Payoff: d.Payoff}
	if a := d.AmountDue; a != nil {
		ofCard := a.Payoff && a.PromotionID != nil && !a.Handled
		if !a.Overdue && !ofCard && !d.movable {
			return false
		}
		item.PromotionID = a.PromotionID
	} else if !d.listed || d.Status != BillNotPaid && d.Status != BillOverdue && !d.movable {
		return false
	}
	return d.movable || t.checkHandled(d.On, s.today(), item) == nil
}

// fillView completes the view v of the bill b, and its due dates, each with its
// status and every link, for the actor.
func (s *Service) fillView(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split, v BillView, dues []BillDue) (
	BillView, []BillDue, error) {
	r := v.Rights
	var err error
	if v.PaidFrom, v.PaidFromName, err = seenPaying(ctx, q, actor, b, sp); err != nil {
		return BillView{}, nil, err
	}
	entries, err := s.splits.EntriesOf(ctx, q, b.ID)
	if err != nil {
		return BillView{}, nil, err
	}
	if r.Anonymous {
		v.Bill, v.Kind = bills.Bill{ID: b.ID, Name: LabelSplitBill, Expected: v.Expected, PaidFrom: v.PaidFrom}, KindBill
	} else if sp != nil && (r.EditSplit || actor == b.Owner) {
		seen := *sp
		seen.PaidFrom = v.PaidFrom
		v.Split = &seen
		if err := q.QueryRow(ctx, `select name from split_groups where id = $1`, sp.GroupID).Scan(&v.GroupName); err != nil {
			return BillView{}, nil, fmt.Errorf("read the name of group %d: %w", sp.GroupID, err)
		}
	}
	var settled, closed []int64
	if len(entries) > 0 {
		if settled, err = splits.SettledDues(ctx, q, b.ID); err != nil {
			return BillView{}, nil, err
		}
		if closed, err = splits.ClosedDues(ctx, q, actor, b.ID, sp); err != nil {
			return BillView{}, nil, err
		}
	}
	member := map[int64]bool{}
	out := []BillDue{}
	for _, x := range dues {
		d := x.Due
		x.Left = x.left()
		if r.Anonymous {
			_, made := entries[d.ID]
			out = append(out, BillDue{Status: x.Status, Left: x.Left, moved: x.moved, Currency: dueCurrency(d, made || sp.Covers(d), v.Currency),
				Due: bills.Due{BillID: d.BillID, ScheduledOn: d.ScheduledOn, On: d.On, Expected: d.Expected, Actual: d.Actual}})
			continue
		}
		in, shared := false, false // in the group that splits this due date
		if e, ok := entries[d.ID]; ok {
			shared = true
			var known bool
			if in, known = member[e.GroupID]; !known {
				if in, err = inGroup(ctx, q, actor, e.GroupID); err != nil {
					return BillView{}, nil, err
				}
				member[e.GroupID] = in
			}
			if in || actor == b.Owner {
				x.Entry, x.Settled = &e, slices.Contains(settled, d.ID)
				x.Can.Percentages = in && r.EditSplit && !x.Settled
				x.Can.Payer = x.Can.Percentages && !slices.ContainsFunc(x.Links, func(l splits.BillLink) bool { return l.SaysPayer })
			} else {
				x.Comment = ""
			}
		} else if sp.Covers(d) {
			in, shared = r.EditSplit, true
		}
		x.Currency = dueCurrency(d, shared, v.Currency)
		x.Can.Change = r.Edit && !slices.Contains(settled, d.ID) && !slices.Contains(closed, d.ID)
		if b.AccountID == nil {
			x.Can.Handle = x.Can.Change && len(x.Links) == 0
			x.Can.Remove = x.Can.Handle && d.Actual == nil && !d.Closed && !b.IsOnly(d)
		} else if slices.Contains(settled, d.ID) {
			x.Can.Handle = false
		}
		if err := hideLinks(ctx, q, actor, x.Links, in, actor == b.Owner && !shared); err != nil {
			return BillView{}, nil, err
		}
		out = append(out, x)
	}
	end := lastOfMonth(s.today())
	for i := range out {
		overdue, left := &v.Overdue, &v.LeftThisMonth
		if out[i].Currency != v.Currency {
			overdue, left = &v.SharedOverdue, &v.SharedLeft
		}
		if !out[i].Settled && !slices.Contains(v.DueCurrencies, out[i].Currency) {
			v.DueCurrencies = append(v.DueCurrencies, out[i].Currency)
		}
		if out[i].Status == BillOverdue {
			v.OverdueCount++
			*overdue += out[i].Left
		}
		if !out[i].On.After(end) {
			*left += out[i].Left
		}
		if v.LastDue == nil || out[i].On.After(*v.LastDue) {
			v.LastDue = &out[i].On
		}
		if v.Next == nil && (out[i].Status == BillOverdue || out[i].Status == BillNotPaid) {
			v.Next = &out[i]
		}
	}
	slices.Sort(v.DueCurrencies)
	v.Place = placeOf(b, v, s.today())
	v.People, err = peopleOf(ctx, q, v, out)
	return v, out, err
}

// statusOf returns the status of a due date. linked says a transaction pays it.
func statusOf(d bills.Due, linked bool, today time.Time) BillStatus {
	switch {
	case d.Closed && !linked:
		return BillClosed
	case linked || d.Actual != nil:
		return BillPaid
	case months.Overdue(d.On, today, false):
		return BillOverdue
	}
	return BillNotPaid
}
