package accounts_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/bills"
	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// How many operations one walk makes, in the normal suite and in a search.
const (
	walkSteps       = 8
	walkSearchSteps = 14
)

// TestBillWalk makes random operations on an entered bill and a loan, and checks the
// rules of docs/design.md after each one. House is Jordan and Casey, and Cabin is Jordan
// and Riley. The loan is Jordan's. The bill is Jordan's or Casey's. Each person has a
// checking account.
//
// The rules, each with its section of docs/design.md:
//
//   - once: a due date has at most one entry, a transaction pays one shared due date,
//     and the parts of a payment never add up to more than the payment (4, 8, 9).
//   - undo: an operation and its undo give the state before (4, 7, 9). The steps name
//     what the design leaves out of this.
//   - offered: what a screen offers works. What is refused changes nothing. The hourly
//     run logs no failure, and a second one finds nothing to do (4, 9).
//   - agree: a bill's page, the Bills list, Paid, Splits, Finance day, the look-ahead and
//     the alerts say the same about each due date (4, 7, 8, 10).
//   - private: nobody reads the names of a group they are not in, a due date that such a
//     group has, or a transaction that nothing shares with them (4, 6).
//   - shares: percentages add up to 100%, and the balances and transfers of a month are
//     those of its paid entries (4).
//   - settled: the entries of a settled month stay as they were (4).
//   - amount: an entry has the total of its transactions, for a loan up to the amount
//     due, and only once that is paid (4).
//   - payer: the transactions of an entry are from one member, its payer (4).
//   - kept: an entry keeps its group and percentages until someone changes that entry
//     (4). An ended split keeps its paid entries and no unpaid one in an open month (4).
//   - credit: what one person links, unlinks or has corrected never lowers what another
//     has paid of the loan (4).
//   - still: sharing, comments and the removal of a paying account move no money (4, 5).
//   - past: a change of a bill or of the loan's details leaves past due dates as they
//     were (4, 8).
//   - month: a new entry is in the first open month from its date on (4).
//
// An entry that myFi makes for a month and a payment that it links by itself stay when the
// operation that led to them is undone, so undo leaves them out.
//
// The normal suite makes 20 short walks. After each step it reads the screens of one
// person, in turn. MYFI_TEST_BILL_WALK_RUNS makes a search of so many walks, which are
// longer and read the screens of everyone. MYFI_TEST_BILL_WALK_PART, as "2/8", runs every
// 8th of them from the third on, so several processes can share them.
// MYFI_TEST_BILL_WALK_STEPS sets how many steps each has: the first ones stay the same.
// MYFI_TEST_BILL_WALK_SHORTEN=1 drops the steps that a failure does not need. With
// MYFI_TEST_BILL_WALK_COUNT=1 each walk prints how often each operation ran.
func TestBillWalk(t *testing.T) {
	t.Parallel()
	runs, part, parts, length, all := int64(20), int64(0), int64(1), walkSteps, false
	if n, err := strconv.ParseInt(os.Getenv("MYFI_TEST_BILL_WALK_RUNS"), 10, 64); err == nil {
		runs, length, all = n, walkSearchSteps, true
	}
	if n, err := strconv.Atoi(os.Getenv("MYFI_TEST_BILL_WALK_STEPS")); err == nil {
		length = n
	}
	if _, err := fmt.Sscanf(os.Getenv("MYFI_TEST_BILL_WALK_PART"), "%d/%d", &part, &parts); err != nil {
		part, parts = 0, 1
	}
	for seed := part; seed < runs; seed += parts {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			steps := make([]int, length)
			for i := range steps {
				steps[i] = i
			}
			w, fault := walkBills(t, seed, steps, all)
			if os.Getenv("MYFI_TEST_BILL_WALK_COUNT") != "" {
				for _, name := range slices.Sorted(maps.Keys(w.counts)) {
					t.Logf("count %s %d %d", strings.ReplaceAll(name, " ", "_"), w.counts[name][0], w.counts[name][1])
				}
			}
			if fault == nil {
				return
			}
			if os.Getenv("MYFI_TEST_BILL_WALK_SHORTEN") != "" {
				w, fault = shortenWalk(t, seed, steps, w, fault)
			}
			t.Errorf("seed %d, rule %q: %s\nsteps:\n  %s", seed, fault.rule, fault.text, strings.Join(w.log, "\n  "))
		})
	}
}

// shortenWalk leaves out each step that the same rule still fails without. A step has
// random numbers of its own, so the others stay much as they were.
func shortenWalk(t *testing.T, seed int64, steps []int, w *billWalk, fault *walkFault) (*billWalk, *walkFault) {
	for again := true; again; {
		again = false
		for i := len(steps) - 1; i >= 0; i-- {
			if i >= len(steps) {
				continue
			}
			fewer := slices.Delete(slices.Clone(steps), i, i+1)
			if v, f := walkBills(t, seed, fewer, true); f != nil && f.rule == fault.rule {
				steps, w, fault, again = fewer, v, f, true
			}
		}
	}
	return w, fault
}

// walkFault is a rule that did not hold.
type walkFault struct{ rule, text string }

// walkGroup is one of the two groups, with the name of its only bill type.
type walkGroup struct {
	id, billType   int64
	name, typeName string
	members        []money.PersonID
}

func (g walkGroup) has(p money.PersonID) bool { return slices.Contains(g.members, p) }

// billWalk is one walk.
type billWalk struct {
	*linkFixture
	r        *rand.Rand
	people   []money.PersonID
	names    map[money.PersonID]string
	groups   []walkGroup
	owner    money.PersonID // of the entered bill
	bill     int64
	loan     int64
	loanBill int64
	checking map[money.PersonID]int64
	payments map[string]walkPayment // by description
	dump     string                 // the SQL that reads every table
	failures *bytes.Buffer          // what the services logged as an error
	settled  map[string]string      // the entries of a month when it was settled, by "group month"
	removed  map[string]bool        // the due dates a person removed
	all      bool                   // the rules read the screens of everyone, not of one person in turn
	turn     int
	onLoan   bool   // most steps are about the loan
	lastLink string // the payment that the step before linked to the loan
	log      []string
	counts   map[string]*[2]int // operations done and refused, by name
}

// walkPayment is a transaction out of someone's checking account.
type walkPayment struct {
	id, account int64
	by          money.PersonID
}

// walkLoose is what an undo does not bring back: an entry goes to the first open month
// (money rules, month assignment), and settling moves the unpaid ones (section 4).
type walkLoose int

const (
	exact       walkLoose = iota
	unpaidMonth           // the month of an unpaid entry
	anyMonth              // the month of any entry
)

// walkStep is one operation, ready to run.
type walkStep struct {
	text    string
	offered bool   // a screen offers it, so it works
	unsure  bool   // a screen offers it, and it can still be refused for its date
	first   func() // what the bank does before it
	act     func() error
	// undo takes it back. nil means that the design does not promise the state before.
	undo func() error
	// loose says what the comparison after undo leaves out.
	loose walkLoose
	still bool // no money moves between people
	// by is whose payment it links, unlinks or corrects on the loan, 0 for none.
	by money.PersonID
	// entry is the one whose percentages it changes, 0 for none.
	entry int64
	// then checks what the design says of this operation alone.
	then func(before, after *walkView)
}

func (w *billWalk) fail(rule, format string, args ...any) {
	panic(&walkFault{rule, fmt.Sprintf(format, args...)})
}

func (w *billWalk) read(what string, err error) {
	if err != nil {
		w.fail("offered", "%s cannot be read: %v", what, err)
	}
}

// walkBills makes the steps of a seed and returns the first rule that fails, nil for none.
func walkBills(t *testing.T, seed int64, steps []int, all bool) (w *billWalk, fault *walkFault) {
	t.Helper()
	w = newBillWalk(t, seed)
	w.all = all
	defer func() {
		if p := recover(); p != nil {
			f, ok := p.(*walkFault)
			if !ok {
				panic(p)
			}
			fault = f
		}
	}()
	before := w.view()
	w.rules(before, before, walkStep{})
	for _, i := range steps {
		w.r = rand.New(rand.NewPCG(uint64(seed), uint64(i))) //nolint:gosec // the same steps on every run
		before = w.step(i, before)
	}
	return w, nil
}

func newBillWalk(t *testing.T, seed int64) *billWalk {
	f := newLinkFixture(t)
	r := rand.New(rand.NewPCG(uint64(seed), 1<<32)) //nolint:gosec // the same start on every run
	w := &billWalk{linkFixture: f, people: []money.PersonID{f.jordan, f.casey, f.riley}, failures: &bytes.Buffer{},
		names:   map[money.PersonID]string{f.jordan: "Jordan", f.casey: "Casey", f.riley: "Riley"},
		settled: map[string]string{}, removed: map[string]bool{}, payments: map[string]walkPayment{}, counts: map[string]*[2]int{}}
	logs := slog.New(slog.NewTextHandler(w.failures, &slog.HandlerOptions{Level: slog.LevelError}))
	f.sp = f.sp.WithLogger(logs)
	f.svc = f.svc.WithLogger(logs).WithSplits(f.sp)
	f.moveTo("2026-12-10")

	cabin := f.cabin("2026-11-01", f.jordan, f.riley)
	f.must(f.sp.UpdateBillType(f.ctx, f.jordan, cabin.GroupID, cabin.BillTypeID, "Repairs",
		[]money.Portion{{Person: f.jordan, BP: 3000}, {Person: f.riley, BP: 7000}}))
	w.groups = []walkGroup{
		{f.group, f.electric, "House", "Electric", []money.PersonID{f.jordan, f.casey}},
		{cabin.GroupID, cabin.BillTypeID, "Cabin", "Repairs", []money.PersonID{f.jordan, f.riley}},
	}
	w.checking = map[money.PersonID]int64{f.jordan: f.everyday,
		f.casey: f.syncedAccount(f.casey, accounts.KindChecking, "Casey Checking"),
		f.riley: f.syncedAccount(f.riley, accounts.KindChecking, "Riley Checking")}
	for _, p := range w.people {
		f.days(p, 1, 15)
		f.balance(w.checking[p], "2026-12-01", 900000)
	}
	w.owner = []money.PersonID{f.jordan, f.jordan, f.casey}[r.IntN(3)]
	in := accounts.BillInput{Name: "Harbor Water", Expected: 13840, FirstOn: day("2026-10-25"), Repeat: bills.Monthly}
	if r.IntN(2) == 0 {
		in.PaidFrom = ptr(w.checking[w.owner])
	}
	w.bill = f.addBill(w.owner, in).ID
	w.loan = f.syncedAccount(f.jordan, accounts.KindLoan, "Juniper Loan")
	// Every other walk is about a loan with four due dates already, which two people pay.
	w.onLoan = seed%2 == 1
	added, loanFrom := "2026-10-20", []string{"2026-11-15", "2026-12-15"}
	if w.onLoan {
		added, loanFrom = "2026-08-20", []string{"2026-09-15", "2026-09-15", "2026-10-15"}
	}
	f.exec(`update accounts set created_at = $2 where id = $1`, w.loan, day(added))
	f.balance(w.loan, "2026-12-01", -25000000)
	f.enter(w.loan, mortgageTerms)
	w.loanBill = f.billOf(w.loan)
	if r.IntN(4) > 0 || w.onLoan {
		f.share(w.loan, f.casey, accounts.RightsEdit)
	}
	if r.IntN(3) == 0 || w.onLoan {
		f.share(w.loan, f.riley, accounts.RightsEdit)
	}
	w.log = append(w.log, fmt.Sprintf("start on 2026-12-10: the bill is %s's, $138.40 monthly from 2026-10-25, and the loan Jordan's, $1,850 on the 15th, added on %s", w.names[w.owner], added))
	// Most walks start with both split already.
	for _, id := range []int64{w.bill, w.loanBill} {
		owner := w.owner
		if id == w.loanBill {
			owner = f.jordan
		}
		r := rand.New(rand.NewPCG(uint64(seed), 1<<33+uint64(id))) //nolint:gosec // the same start on every run
		g := w.groups[r.IntN(2)]
		if !g.has(owner) || r.IntN(5) == 0 && (id == w.bill || !w.onLoan) {
			continue
		}
		on := map[int64][]string{w.bill: {"2026-10-25", "2026-11-25", "2026-12-25"}, w.loanBill: loanFrom}[id]
		in := splits.SplitInput{GroupID: g.id, BillTypeID: g.billType, Payer: g.members[r.IntN(2)], FromOn: day(on[r.IntN(len(on))])}
		f.split(owner, id, in)
		w.log = append(w.log, fmt.Sprintf("   %s splits %s with %s from %s, paid by %s", w.names[owner], w.billName(id), g.name, in.FromOn.Format(time.DateOnly), w.names[in.Payer]))
	}
	f.generate()

	rows, err := f.db.Query(f.ctx, `select format('select %L, coalesce(string_agg(t::text, E''\n'' order by t::text), '''') from %I t', tablename, tablename)
		from pg_tables where schemaname = 'public' order by tablename`)
	f.check(err)
	each, err := pgx.CollectRows(rows, pgx.RowTo[string])
	f.check(err)
	w.dump = strings.Join(each, " union all ")
	return w
}

// step picks an operation, runs it and checks the rules. It returns the state after it.
func (w *billWalk) step(i int, before *walkView) *walkView {
	ops := w.operations()
	for i, o := range ops {
		if w.onLoan && slices.Contains([]string{"link to the loan", "unlink", "mark", "undo a mark", "settle a month", "reopen a month", "correct an amount", "correct a date"}, o.name) {
			ops[i].weight *= 3
		}
	}
	total := 0
	for _, o := range ops {
		total += o.weight
	}
	var s *walkStep
	var name string
	var who money.PersonID
	for try := 0; s == nil && try < 20; try++ {
		n := w.r.IntN(total)
		for _, o := range ops {
			if n -= o.weight; n < 0 {
				who = w.people[w.r.IntN(len(w.people))]
				name, s = o.name, o.make(who, before)
				break
			}
		}
		// Most steps are ones that the person is offered.
		if s != nil && !s.offered && !s.unsure && w.r.IntN(5) > 0 {
			s = nil
		}
	}
	if s == nil {
		return before
	}
	count := w.counts[name]
	if count == nil {
		count = new([2]int)
		w.counts[name] = count
	}
	if s.first != nil {
		s.first()
	}
	label := fmt.Sprintf("%d. %s, %s: %s", i, w.clk.now().Format(time.DateOnly), w.names[who], s.text)
	w.log = append(w.log, label)
	stored := w.tables()
	w.failures.Reset()
	err := s.act()
	linked := w.lastLink
	w.lastLink = ""
	if w.failures.Len() > 0 {
		w.fail("offered", "%s logged %s", s.text, w.failures)
	}
	if err != nil {
		count[1]++
		w.log[len(w.log)-1] += fmt.Sprintf(" => refused: %v", err)
		if !isAnswer(err) {
			w.fail("offered", "%s failed: %v", s.text, err)
		}
		if s.offered {
			w.fail("offered", "%s is offered, and the answer is: %v", s.text, err)
		}
		if diff := tableDiff(stored, w.tables()); diff != "" {
			w.fail("offered", "%s was refused and changed %s", s.text, diff)
		}
		return before
	}
	count[0]++
	after := w.view()
	w.log[len(w.log)-1] += " => " + after.summary()
	if strings.HasPrefix(s.text, "link ") && s.by != 0 {
		w.lastLink = s.text[strings.LastIndex(s.text, " ")+1:]
	}
	if linked != "" && strings.HasSuffix(s.text, linked) {
		s.by = 0 // the undo of that link
	}
	w.rules(before, after, *s)
	if s.undo != nil && w.r.IntN(2) == 0 {
		undone := w.counts["undo of "+name]
		if undone == nil {
			undone = new([2]int)
			w.counts["undo of "+name] = undone
		}
		w.log = append(w.log, "   its undo")
		if err := s.undo(); err != nil {
			undone[1]++
			w.fail("undo", "%s cannot be undone: %v", s.text, err)
		}
		undone[0]++
		w.lastLink = ""
		back := w.view()
		w.log[len(w.log)-1] += " => " + back.summary()
		if before.automatic() != after.automatic() || after.automatic() != back.automatic() {
			w.log[len(w.log)-1] += " (myFi linked by itself)"
		} else if diff := textDiff(before.text(s.loose), back.text(s.loose)); diff != "" {
			w.fail("undo", "%s and its undo changed\n%s", s.text, diff)
		}
		w.rules(after, back, walkStep{entry: s.entry})
		after = back
	}
	return w.hourly(after)
}

// hourly runs the hourly job twice. The second run has nothing to do.
func (w *billWalk) hourly(before *walkView) *walkView {
	w.failures.Reset()
	stored := w.tables()
	_, err := w.sp.GenerateDue(w.ctx)
	if err != nil || w.failures.Len() > 0 {
		w.fail("offered", "the hourly run failed: %v %s", err, w.failures)
	}
	ran := w.tables()
	after := before
	if tableDiff(stored, ran) != "" {
		after = w.view()
		w.log = append(w.log, "   the hourly run => "+after.summary())
		w.rules(before, after, walkStep{})
	}
	if _, err := w.sp.GenerateDue(w.ctx); err != nil {
		w.fail("offered", "the second hourly run failed: %v", err)
	}
	if diff := tableDiff(ran, w.tables()); diff != "" {
		w.fail("offered", "the second hourly run changed %s", diff)
	}
	return after
}

// isAnswer reports whether err is one that a screen shows, and no failure of the server.
func isAnswer(err error) bool {
	var conflict *accounts.ConflictError
	var invalid *accounts.ValidationError
	var splitConflict *splits.ConflictError
	var splitInvalid *splits.ValidationError
	return errors.As(err, &conflict) || errors.As(err, &invalid) || errors.As(err, &splitConflict) || errors.As(err, &splitInvalid) ||
		errors.Is(err, accounts.ErrNotFound) || errors.Is(err, accounts.ErrForbidden) || errors.Is(err, splits.ErrNotFound) || errors.Is(err, accounts.ErrNotSplit)
}

func (w *billWalk) tables() map[string]string {
	rows, err := w.db.Query(w.ctx, w.dump)
	w.check(err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, text string
		w.check(rows.Scan(&name, &text))
		out[name] = text
	}
	w.check(rows.Err())
	return out
}

func tableDiff(a, b map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(a)) {
		if a[name] != b[name] {
			return name + ":\n" + textDiff(strings.Split(a[name], "\n"), strings.Split(b[name], "\n"))
		}
	}
	return ""
}

// textDiff lists the lines that only one side has.
func textDiff(a, b []string) string {
	var out []string
	for _, l := range a {
		if !slices.Contains(b, l) {
			out = append(out, "    before: "+l)
		}
	}
	for _, l := range b {
		if !slices.Contains(a, l) {
			out = append(out, "    after:  "+l)
		}
	}
	return strings.Join(out, "\n")
}

// walkDue is a due date as one person sees it.
type walkDue struct {
	accounts.BillDue
	bill  int64
	links []walkLink
}

// walkLink is a transaction of a due date. name is its description, also for someone who
// may not read that, and "" when it can be one of several.
type walkLink struct {
	splits.BillLink
	name string
}

func (d walkDue) paid() bool {
	return d.Status == accounts.BillPaid || d.Status == accounts.BillClosed
}

func (d walkDue) key() string {
	return fmt.Sprintf("%d %s", d.bill, d.ScheduledOn.Format(time.DateOnly))
}

// total is what its transactions add up to.
func (d walkDue) total() (sum money.Cents) {
	for _, l := range d.links {
		sum -= l.Amount
	}
	return sum
}

// walkPage is a bill as one person sees it.
type walkPage struct {
	view accounts.BillView
	dues []walkDue
}

// walkEntry is a split entry as it is stored.
type walkEntry struct {
	id, group, bill, due int64
	payer                money.PersonID
	on, month            time.Time
	actual               *money.Cents
	portions             string
	live                 bool
}

// walkView is everything the rules compare at one moment.
type walkView struct {
	w       *billWalk
	pages   map[money.PersonID]map[int64]walkPage
	months  map[int64][]splits.MonthView // by group
	due     []accounts.Due               // the loan's, as Jordan sees them
	entries map[int64]walkEntry
}

func (w *billWalk) view() *walkView {
	v := &walkView{w: w, pages: map[money.PersonID]map[int64]walkPage{}, months: map[int64][]splits.MonthView{}, entries: map[int64]walkEntry{}}
	for _, p := range w.people {
		v.pages[p] = map[int64]walkPage{}
		for _, id := range []int64{w.bill, w.loanBill} {
			view, dues, err := w.svc.GetBill(w.ctx, p, id)
			if isNotFound(err) {
				continue
			}
			w.read("the bill's page", err)
			page := walkPage{view: view}
			for _, d := range dues {
				page.dues = append(page.dues, walkDue{d, id, w.named(d)})
			}
			v.pages[p][id] = page
		}
	}
	for _, g := range w.groups {
		list, err := w.sp.ListMonths(w.ctx, g.members[0], g.id)
		w.read("the months", err)
		for _, s := range list {
			m, err := w.sp.GetMonth(w.ctx, g.members[1], g.id, s.Month)
			w.read("the month", err)
			v.months[g.id] = append(v.months[g.id], m)
		}
	}
	if w.scalar(`select count(*) from accounts where id = $1 and removed_at is null`, w.loan) == 1 {
		var err error
		v.due, err = w.svc.DueFor(w.ctx, w.jordan, w.loan)
		w.read("the loan's amounts due", err)
	}
	rows, err := w.db.Query(w.ctx, `select e.id, e.group_id, d.bill_id, d.id, e.payer_id, e.bill_date, e.month, e.actual_cents, e.deleted_at is null,
			(select coalesce(string_agg(p.person_id || ':' || p.bp, ' ' order by p.person_id), '') from split_entry_portions p where p.entry_id = e.id)
		from split_entries e join bill_dues d on d.id = e.bill_due_id order by e.id`)
	w.check(err)
	defer rows.Close()
	for rows.Next() {
		var e walkEntry
		w.check(rows.Scan(&e.id, &e.group, &e.bill, &e.due, &e.payer, &e.on, &e.month, &e.actual, &e.live, &e.portions))
		v.entries[e.id] = e
	}
	w.check(rows.Err())
	return v
}

// named finds the payments that a person may not read, by their day.
func (w *billWalk) named(d accounts.BillDue) (out []walkLink) {
	for _, l := range d.Links {
		name := l.Description
		if name == "" {
			rows, err := w.db.Query(w.ctx, `select snap_description from payment_links where snap_posted_on = $1 and $2::bigint = $3::bigint
				union all select snap_description from bill_links where snap_posted_on = $1 and bill_due_id = $4`, l.PostedOn, d.BillID, w.loanBill, d.ID)
			w.check(err)
			all, err := pgx.CollectRows(rows, pgx.RowTo[string])
			w.check(err)
			if len(all) == 1 {
				name = all[0]
			}
		}
		out = append(out, walkLink{l, name})
	}
	return out
}

// owned are the due dates of a bill as its owner sees them.
func (v *walkView) owned(bill int64) []walkDue {
	if bill == v.w.bill {
		return v.pages[v.w.owner][bill].dues
	}
	return v.pages[v.w.jordan][bill].dues
}

func centsText(c *money.Cents) string {
	if c == nil {
		return "-"
	}
	return fmt.Sprint(*c)
}

func (w *billWalk) groupName(id int64) string {
	for _, g := range w.groups {
		if g.id == id {
			return g.name
		}
	}
	return "nobody"
}

// dueLine is a due date as the steps of a failure show it.
func (w *billWalk) dueLine(d walkDue, loose walkLoose) string {
	text := fmt.Sprintf("%s on %s %s/%s %s %s", d.ScheduledOn.Format(time.DateOnly), d.On.Format(time.DateOnly), centsText(d.Expected), centsText(d.Actual), d.Currency, d.Status)
	// The entry of a due date moved to this month stays when that moves back. It is unpaid.
	if e := d.Entry; e != nil && (loose != anyMonth || e.Actual != nil) {
		text += fmt.Sprintf(" %s/%s by %s %v", w.groupName(e.GroupID), centsText(e.Actual), w.names[e.Payer], e.Portions)
		if loose == exact || loose == unpaidMonth && e.Actual != nil {
			text += " in " + e.Month.String()
		}
	}
	if d.EntryHidden {
		text += " hidden"
	}
	links := []string{}
	for _, l := range d.links {
		links = append(links, fmt.Sprintf("%s:%d", l.name, -l.Amount))
	}
	slices.Sort(links)
	if len(links) > 0 {
		text += " " + strings.Join(links, " ")
	}
	if d.Comment != "" {
		text += " " + d.Comment
	}
	return text
}

// text is the state that an operation and its undo leave as it was.
func (v *walkView) text(loose walkLoose) (out []string) {
	w := v.w
	for _, p := range w.people {
		for _, id := range []int64{w.bill, w.loanBill} {
			page, ok := v.pages[p][id]
			if !ok {
				continue
			}
			who := fmt.Sprintf("%s, bill %d: ", w.names[p], id)
			out = append(out, fmt.Sprintf("%s%s expects %s, split with %q", who, page.view.Name, centsText(page.view.Expected), page.view.GroupName))
			// The page has the next unpaid due date, and a later one only once somebody changed
			// it. That one stays when the change is undone.
			next := false
			for _, d := range page.dues {
				ahead := !d.paid() && !d.On.Before(w.clk.now().Truncate(24*time.Hour)) && d.Entry == nil && !d.EntryHidden
				if !ahead || !next {
					out = append(out, who+w.dueLine(d, loose))
				}
				next = next || ahead
			}
		}
	}
	for _, d := range v.due {
		out = append(out, fmt.Sprintf("loan: %s %d/%d covered %v handled %v", d.DueOn.Format(time.DateOnly), d.Paid, d.Amount, d.Covered, d.Handled))
	}
	if loose != anyMonth {
		return append(out, v.balances()...)
	}
	for _, g := range v.w.groups {
		net := map[money.PersonID]money.Cents{}
		for _, m := range v.months[g.id] {
			for _, b := range m.Balances {
				net[b.Person] += b.Net
			}
		}
		out = append(out, fmt.Sprintf("%s: %v", g.name, net))
	}
	return out
}

// automatic counts the links that myFi made by itself. It can link a transaction that fits
// a private bill after any change (section 9).
func (v *walkView) automatic() (n int) {
	for _, d := range v.owned(v.w.bill) {
		for _, l := range d.Links {
			if l.Automatic {
				n++
			}
		}
	}
	return n
}

// balances is who paid what and who owes whom in each month, without the empty ones.
func (v *walkView) balances() (out []string) {
	for _, g := range v.w.groups {
		for _, m := range v.months[g.id] {
			if slices.ContainsFunc(m.Balances, func(b money.Balance) bool { return b.Paid != 0 || b.Share != 0 }) {
				out = append(out, fmt.Sprintf("%s %s: %+v, settled %v", g.name, m.Month, m.Balances, m.Settled != nil))
			}
		}
	}
	return out
}

// summary is the state in one line, for the steps of a failure.
func (v *walkView) summary() string {
	w := v.w
	var out []string
	for _, c := range []struct {
		name string
		id   int64
	}{{"bill", w.bill}, {"loan", w.loanBill}} {
		var dues []string
		for _, d := range v.owned(c.id) {
			text := fmt.Sprintf("%s %s %s", d.ScheduledOn.Format("01-02"), centsText(d.Expected), d.Status)
			if e := d.Entry; e != nil {
				text += fmt.Sprintf(" %s %s", w.groupName(e.GroupID), w.names[e.Payer])
			} else if d.EntryHidden {
				text += " hidden"
			}
			for _, l := range d.links {
				text += " " + l.name
			}
			dues = append(dues, text)
		}
		out = append(out, c.name+" ["+strings.Join(dues, "; ")+"]")
	}
	return strings.Join(out, " ")
}

// credit is what each person has paid of the loan's shared due dates that are not marked, nil
// when Jordan cannot tell whose a payment is.
func (v *walkView) credit() map[money.PersonID]money.Cents {
	out := map[money.PersonID]money.Cents{}
	for _, d := range v.owned(v.w.loanBill) {
		if d.Entry == nil || d.Status == accounts.BillClosed || d.Expected == nil {
			continue
		}
		by := map[money.PersonID]money.Cents{}
		for _, l := range d.links {
			if l.name == "" {
				return nil
			}
			by[v.w.payments[l.name].by] -= l.Amount
		}
		for p, c := range by {
			out[p] += min(c, *d.Expected)
		}
	}
	return out
}

// rules checks every rule after the step s, which led from before to after.
func (w *billWalk) rules(before, after *walkView, s walkStep) {
	w.turn++
	w.once(after)
	w.amounts(after)
	w.shares(after)
	w.settledStay(after)
	w.keptEntries(before, after, s)
	if s.by != 0 {
		was, now := before.credit(), after.credit()
		for _, p := range w.people {
			if was != nil && now != nil && p != s.by && now[p] < was[p] {
				w.fail("credit", "%s lowered what %s paid of the loan from %d to %d", s.text, w.names[p], was[p], now[p])
			}
		}
	}
	if s.still {
		if diff := textDiff(before.balances(), after.balances()); diff != "" {
			w.fail("still", "%s moved money\n%s", s.text, diff)
		}
	}
	if s.then != nil {
		s.then(before, after)
	}
	for _, p := range w.people {
		if !w.all && p != w.people[w.turn%len(w.people)] {
			continue
		}
		read := w.screens(p)
		w.agree(p, after, read)
		w.private(p, after, read)
	}
}

func (w *billWalk) once(v *walkView) {
	group := map[int64]int64{}
	for _, id := range slices.Sorted(maps.Keys(v.entries)) {
		if e := v.entries[id]; e.live {
			if group[e.due] != 0 {
				w.fail("once", "the due date of %s has an entry of %s and one of %s", e.on.Format(time.DateOnly), w.groupName(group[e.due]), w.groupName(e.group))
			}
			group[e.due] = e.group
		}
	}
	parts, shared, private, bill := map[string]money.Cents{}, map[string]string{}, map[string]string{}, map[string]int64{}
	for _, id := range []int64{w.bill, w.loanBill} {
		seen := map[string]bool{}
		for _, d := range v.owned(id) {
			if seen[d.key()] {
				w.fail("once", "the due date %s is there twice", d.key())
			}
			if seen[d.key()] = true; w.removed[d.key()] {
				w.fail("once", "the due date %s was removed, and came back", d.key())
			}
			for _, l := range d.links {
				name := l.name
				if name == "" {
					continue
				}
				parts[name] += -l.Amount
				if bill[name] != 0 && bill[name] != id {
					w.fail("once", "%s pays the bill and the loan", name)
				}
				bill[name] = id
				switch {
				case d.Entry == nil && !d.EntryHidden && id == w.loanBill:
					private[name] = d.key()
				case shared[name] != "":
					w.fail("once", "%s pays %s and %s", name, shared[name], d.key())
				default:
					shared[name] = d.key()
				}
				if shared[name] != "" && private[name] != "" {
					w.fail("once", "%s pays the shared %s and the private %s", name, shared[name], private[name])
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(parts)) {
		all := money.Cents(w.scalar(`select coalesce(sum(abs(c)), 0) from (select snap_amount_cents c from bill_links where snap_description = $1
			union all select counted_cents from payment_links where snap_description = $1) l`, name))
		if parts[name] > all {
			w.fail("once", "%s is linked for %d and pays %d", name, all, parts[name])
		}
	}
	var paid money.Cents
	for _, d := range v.due {
		if !d.Handled {
			paid += d.Paid
		}
	}
	if all := money.Cents(w.scalar(`select coalesce(sum(counted_cents), 0) from payment_links where target_account_id = $1`, w.loan)); paid > all {
		w.fail("once", "the loan's due dates have %d paid, and its payments are %d", paid, all)
	}
}

func (w *billWalk) amounts(v *walkView) {
	for _, id := range []int64{w.bill, w.loanBill} {
		for _, d := range v.owned(id) {
			by := map[money.PersonID]bool{}
			for _, l := range d.links {
				if l.name != "" {
					by[w.payments[l.name].by] = true
				}
			}
			if d.Entry == nil || d.Settled {
				continue
			}
			if d.Currency != "USD" {
				w.fail("amount", "the shared due date %s is in %s", d.key(), d.Currency)
			}
			if len(by) > 1 || len(by) == 1 && !by[d.Entry.Payer] {
				w.fail("payer", "the entry of %s is paid by %s, and its payments are from others too: %s", d.key(), w.names[d.Entry.Payer], w.dueLine(d, exact))
			}
			for _, g := range w.groups {
				if g.id == d.Entry.GroupID && !g.has(d.Entry.Payer) {
					w.fail("payer", "%s pays %s and is not in %s", w.names[d.Entry.Payer], d.key(), g.name)
				}
			}
			got, sum := d.Entry.Actual, d.total()
			switch {
			case id == w.bill && len(d.Links) > 0:
				if got == nil || *got != sum {
					w.fail("amount", "the entry of %s has %s, and its transactions %d", d.key(), centsText(got), sum)
				}
			case id == w.loanBill && d.Expected != nil:
				full := d.Status == accounts.BillClosed || sum >= *d.Expected
				if full != (got != nil) || got != nil && *got != *d.Expected {
					w.fail("amount", "the entry of %s has %s, its transactions %d, and the amount due is %d (%s)", d.key(), centsText(got), sum, *d.Expected, d.Status)
				}
			}
			if (got != nil) != d.paid() {
				w.fail("agree", "%s is %s, and its entry has %s", d.key(), d.Status, centsText(got))
			}
		}
	}
}

func (w *billWalk) shares(v *walkView) {
	for _, g := range w.groups {
		for _, m := range v.months[g.id] {
			var in []money.BillSplit
			for _, e := range m.Bills {
				if err := money.ValidatePortions(e.Portions); err != nil {
					w.fail("shares", "an entry of %s in %s: %v", g.name, m.Month, err)
				}
				if e.Actual != nil {
					in = append(in, money.BillSplit{Payer: e.Payer, Amount: *e.Actual, Portions: e.Portions})
				}
				stored := v.entries[e.ID]
				if !stored.live || stored.group != g.id || months.Of(stored.month) != m.Month || centsText(stored.actual) != centsText(e.Actual) {
					w.fail("shares", "%s in %s lists %+v, and the entry is %+v", g.name, m.Month, e, stored)
				}
			}
			want, err := money.Balances(g.members, in)
			w.check(err)
			if !slices.Equal(want, m.Balances) {
				w.fail("shares", "the balances of %s in %s are %+v, and its entries make %+v", g.name, m.Month, m.Balances, want)
			}
			left := map[money.PersonID]money.Cents{}
			for _, b := range want {
				left[b.Person] += b.Net
			}
			for _, t := range m.Transfers {
				left[t.From] += t.Amount
				left[t.To] -= t.Amount
			}
			for _, p := range w.people {
				if left[p] != 0 {
					w.fail("shares", "the transfers of %s in %s leave %s with %d: %+v", g.name, m.Month, w.names[p], left[p], m.Transfers)
				}
			}
		}
	}
}

// settledStay keeps the entries of each settled month and compares them from then on.
func (w *billWalk) settledStay(v *walkView) {
	now := map[string]string{}
	for _, g := range w.groups {
		for _, m := range v.months[g.id] {
			if m.Settled == nil {
				continue
			}
			var lines []string
			for _, e := range m.Bills {
				lines = append(lines, fmt.Sprintf("%d %s %s by %s %v", e.ID, e.Date.Format(time.DateOnly), centsText(e.Actual), w.names[e.Payer], e.Portions))
			}
			slices.Sort(lines)
			key := g.name + " " + m.Month.String()
			now[key] = strings.Join(append(lines, fmt.Sprint(m.Transfers)), "\n")
			if was, ok := w.settled[key]; ok && was != now[key] {
				w.fail("settled", "%s is settled and changed\n%s", key, textDiff(strings.Split(was, "\n"), strings.Split(now[key], "\n")))
			}
		}
	}
	w.settled = now
}

func (w *billWalk) keptEntries(before, after *walkView, s walkStep) {
	for _, id := range slices.Sorted(maps.Keys(after.entries)) {
		now := after.entries[id]
		was, had := before.entries[id]
		if had && was.live && now.live && id != s.entry && (was.portions != now.portions || was.group != now.group) {
			w.fail("kept", "the entry of %s had %s of %s, and has %s of %s", now.on.Format(time.DateOnly), was.portions, w.groupName(was.group), now.portions, w.groupName(now.group))
		}
		if now.live && !had {
			want := w.openMonth(after, now.group, months.Of(now.on))
			if got := months.Of(now.month); got != want {
				w.fail("month", "the new entry of %s is in %s, and the first open month is %s", now.on.Format(time.DateOnly), got, want)
			}
		}
	}
}

// openMonth is the first month from m on that the group has not settled.
func (w *billWalk) openMonth(v *walkView, group int64, m months.Month) months.Month {
	for slices.ContainsFunc(v.months[group], func(o splits.MonthView) bool { return o.Month == m && o.Settled != nil }) {
		m = m.Next()
	}
	return m
}

// payerOf is who pays a due date now.
func (w *billWalk) payerOf(d walkDue, page walkPage) money.PersonID {
	switch {
	case d.Entry != nil:
		return d.Entry.Payer
	case d.EntryHidden:
		return 0
	case page.view.Split.Covers(d.Due):
		return page.view.Split.Payer
	case d.bill == w.bill:
		return w.owner
	}
	return w.jordan
}

// walkScreens is what one person reads on the screens that list every bill.
type walkScreens struct {
	bills  []accounts.BillView
	day    accounts.FinanceDay
	alerts []accounts.Attention
}

func (w *billWalk) screens(p money.PersonID) (s walkScreens) {
	var err error
	s.bills, err = w.svc.ListBills(w.ctx, p)
	w.read("Bills", err)
	s.day, err = w.svc.FinanceDay(w.ctx, p, nil)
	w.read("the finance day", err)
	alerts, err := w.svc.NeedsAttention(w.ctx, p)
	s.alerts = alerts.Items
	w.read("the alerts", err)
	return s
}

// agree compares what one person reads of each due date on every screen.
func (w *billWalk) agree(p money.PersonID, v *walkView, read walkScreens) {
	who := w.names[p]
	if diff := w.paidDiffers(p); diff != "" {
		w.fail("agree", "Paid for %s: %s", who, diff)
	}
	list, fd, alerts := read.bills, read.day, read.alerts
	today := w.clk.now().Truncate(24 * time.Hour)
	for _, id := range []int64{w.bill, w.loanBill} {
		listed := 0
		for _, b := range list {
			if b.ID == id {
				listed++
			}
		}
		if listed > 1 {
			w.fail("agree", "Bills for %s has bill %d %d times", who, id, listed)
		}
		page, sees := v.pages[p][id]
		if !sees {
			if listed > 0 {
				w.fail("agree", "Bills for %s has bill %d, which has no page", who, id)
			}
			continue
		}
		var first *walkDue
		overdue := 0
		for i, d := range page.dues {
			if late := !d.paid() && d.On.Before(today); late != (d.Status == accounts.BillOverdue) {
				w.fail("agree", "%s for %s is %s on %s", d.key(), who, d.Status, today.Format(time.DateOnly))
			}
			if d.paid() != (d.Left == 0) {
				w.fail("agree", "%s for %s is %s with %d left", d.key(), who, d.Status, d.Left)
			}
			if d.Status == accounts.BillOverdue {
				overdue++
			}
			if !d.paid() && (first == nil || d.On.Before(first.On)) {
				first = &page.dues[i]
			}
		}
		if page.view.OverdueCount != overdue {
			w.fail("agree", "bill %d for %s counts %d overdue, and lists %d", id, who, page.view.OverdueCount, overdue)
		}
		if next := page.view.Next; (next == nil) != (first == nil) || next != nil && !next.On.Equal(first.On) {
			w.fail("agree", "bill %d for %s is next on %+v, and its oldest unpaid due date is %+v", id, who, next, first)
		}
		// A bill that repeats stays in Upcoming also when what it lists is paid.
		if up := page.view.Place == accounts.PlaceUpcoming; first != nil && !up || first == nil && up && page.view.Schedule.StoppedOn != nil {
			w.fail("agree", "bill %d for %s is in %s, and its oldest unpaid due date is %+v", id, who, page.view.Place, first)
		}
		if det := w.details(); id == w.loanBill && det != nil && page.view.Schedule.DueDay() != det.DueDay {
			w.fail("agree", "the loan is due on day %d, and its bill for %s on day %d", det.DueDay, who, page.view.Schedule.DueDay())
		}
		w.alertsAgree(p, page, alerts)
		w.daysAgree(p, page, fd, today)
	}
	for _, d := range v.due {
		for _, o := range v.pages[w.jordan][w.loanBill].dues {
			if !o.On.Equal(d.DueOn) {
				continue
			}
			if d.Handled != (o.Status == accounts.BillClosed) || d.Covered != (o.Status == accounts.BillPaid) && !d.Handled || o.Expected != nil && *o.Expected != d.Amount {
				w.fail("agree", "the loan's amount due is %d/%d covered %v handled %v, and on its bill %s", d.Paid, d.Amount, d.Covered, d.Handled, w.dueLine(o, exact))
			}
		}
	}
	for _, g := range w.groups {
		if !g.has(p) {
			continue
		}
		for _, m := range v.months[g.id] {
			for _, e := range m.Bills {
				if e.BillID == nil {
					continue
				}
				for _, d := range v.pages[p][*e.BillID].dues {
					if d.ID == *e.DueID && (d.Entry == nil || d.Entry.ID != e.ID || centsText(d.Entry.Actual) != centsText(e.Actual)) {
						w.fail("agree", "%s has %+v in %s, and its page for %s is %s", g.name, e, m.Month, who, w.dueLine(d, exact))
					}
				}
			}
		}
	}
}

// alertsAgree: an overdue due date that a group shares is an alert for its payer alone,
// and any other for the owner of the bill and the people who can edit its account.
func (w *billWalk) alertsAgree(p money.PersonID, page walkPage, alerts []accounts.Attention) {
	for _, d := range page.dues {
		n := 0
		for _, a := range alerts {
			onBill := a.Kind == accounts.KindAttentionBill && a.BillID != nil && *a.BillID == d.bill && a.ScheduledOn != nil && a.ScheduledOn.Equal(d.ScheduledOn)
			onLoan := a.Kind == accounts.KindAttentionDue && d.bill == w.loanBill && a.AccountID != nil && *a.AccountID == w.loan && a.On != nil && a.On.Equal(d.On)
			if onBill || onLoan {
				n++
			}
		}
		shared := d.Entry != nil || d.EntryHidden || page.view.Split.Covers(d.Due)
		payer := w.payerOf(d, page) == p
		want := 0
		if d.Status == accounts.BillOverdue && payer {
			want = 1
		}
		if n != want && (shared || payer || n > 1 || d.Status != accounts.BillOverdue) {
			w.fail("agree", "%s has %d alerts about %d %s, and its payer is %s", w.names[p], n, d.bill, w.dueLine(d, exact), w.names[w.payerOf(d, page)])
		}
	}
}

// daysAgree compares the finance day and the look-ahead with the bill's page.
func (w *billWalk) daysAgree(p money.PersonID, page walkPage, fd accounts.FinanceDay, today time.Time) {
	who := w.names[p]
	if page.view.Rights.Anonymous || !fd.FinanceDaysSet { // there is no finance day then
		return
	}
	bill := page.view.ID
	ahead := map[string]money.Cents{}
	items := map[string]int{}
	for _, panel := range fd.Panels {
		for _, it := range panel.ToPay {
			for _, d := range page.dues {
				same := it.BillID != nil && *it.BillID == bill && it.ScheduledOn != nil && it.ScheduledOn.Equal(d.ScheduledOn)
				if it.Due != nil && bill == w.loanBill && it.Due.AccountID == w.loan {
					same = it.Due.DueOn.Equal(d.On)
				}
				if !same {
					continue
				}
				if items[d.key()]++; it.Covered != d.paid() && (it.Due == nil || it.Due.Handled != d.paid()) {
					w.fail("agree", "the finance day of %s has %s %s covered %v, and its page says %s", who, d.key(), it.Kind, it.Covered, d.Status)
				}
				if it.Overdue != (d.Status == accounts.BillOverdue) {
					w.fail("agree", "the finance day of %s has %s overdue %v, and its page says %s", who, d.key(), it.Overdue, d.Status)
				}
			}
		}
		for _, point := range panel.LookAheadItems {
			for _, it := range point {
				if it.BillID == bill || bill == w.loanBill && it.Kind == "due" && it.RefID == w.loan {
					ahead[later(it.On, today).Format(time.DateOnly)] -= it.Amount // an overdue one comes off today
				}
			}
		}
	}
	want := map[string]money.Cents{}
	for _, d := range page.dues {
		if items[d.key()] > 1 && w.payerOf(d, page) == p {
			w.fail("agree", "the finance day of %s has %s %d times", who, d.key(), items[d.key()])
		}
		if d.Currency != "USD" || page.view.Currency != "USD" {
			return
		}
		if w.payerOf(d, page) != p {
			return
		}
		want[later(d.On, today).Format(time.DateOnly)] += d.Left
	}
	for _, on := range slices.Sorted(maps.Keys(want)) {
		if ahead[on] != want[on] {
			w.fail("agree", "the look-ahead of %s takes %d off for bill %d on %s, and its page has %d left", who, ahead[on], bill, on, want[on])
		}
	}
}

func later(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

// private looks for what a person may not read in everything they can read.
func (w *billWalk) private(p money.PersonID, v *walkView, read walkScreens) {
	who := w.names[p]
	all := []any{read.bills, read.day, read.alerts}
	add := func(what string, got any, err error) {
		w.read(what, err)
		all = append(all, got)
	}
	paid, err := w.svc.PaidBills(w.ctx, p, nil)
	add("Paid", paid, err)
	last := paid.Last
	for m := paid.First; !last.Before(m); m = m.Next() {
		month, err := w.svc.PaidBills(w.ctx, p, &m)
		add("Paid", month, err)
	}
	waiting, err := w.svc.EntriesToLink(w.ctx, p)
	add("the entries to link", waiting, err)
	for _, id := range []int64{w.bill, w.loanBill} {
		if page, ok := v.pages[p][id]; ok {
			all = append(all, page.view)
			for _, d := range page.dues {
				all = append(all, d.BillDue)
			}
		}
	}
	raw, err := json.Marshal(all)
	w.check(err)
	text := string(raw)
	for _, g := range w.groups {
		if g.has(p) {
			continue
		}
		for _, name := range []string{g.name, g.typeName} {
			if i := strings.Index(text, `"`+name+`"`); i >= 0 {
				w.fail("private", "%s is not in %s and reads %q: %s", who, g.name, name, text[max(0, i-200):min(len(text), i+100)])
			}
		}
		if _, err := w.sp.ListMonths(w.ctx, p, g.id); !errors.Is(err, splits.ErrNotFound) {
			w.fail("private", "%s is not in %s and reads its months: %v", who, g.name, err)
		}
	}

	rights := func(account int64) bool {
		return w.scalar(`select count(*) from accounts a where a.id = $1 and a.removed_at is null and (a.owner_id = $2
			or exists (select 1 from account_shares s where s.account_id = a.id and s.person_id = $2))`, account, int64(p)) > 0
	}
	readable := map[string]bool{}
	entryOf := map[int64]walkEntry{}
	for _, e := range v.entries {
		if e.live {
			entryOf[e.due] = e
		}
	}
	member := func(group int64) bool {
		return slices.ContainsFunc(w.groups, func(g walkGroup) bool { return g.id == group && g.has(p) })
	}
	onLoan := rights(w.loan)
	for _, id := range []int64{w.bill, w.loanBill} {
		page, sees := v.pages[p][id]
		owner := id == w.bill && p == w.owner || id == w.loanBill && p == w.jordan
		paidFrom := w.scalar(`select coalesce((select paid_from_account_id from bill_splits where bill_id = $1 and ended_on is null), case
			when exists (select 1 from bill_splits where bill_id = $1 and ended_on is null) then null else (select paid_from_account_id from bills where id = $1) end, 0)`, id)
		onAccount := id == w.loanBill && onLoan || paidFrom != 0 && rights(paidFrom)
		for _, d := range v.owned(id) {
			e, has := entryOf[d.ID]
			if d.ID == 0 {
				has = false
			}
			mine := has && member(e.group)
			sp := v.pages[w.jordan][id].view.Split // Jordan is in both groups
			running := !has && sp.Covers(d.Due) && member(sp.GroupID)
			for _, l := range d.links {
				if mine || running || id == w.loanBill && onLoan || !has && (owner || onAccount) {
					readable[l.name] = true
				}
			}
			if d.Comment != "" && !owner && has && !mine && strings.Contains(text, d.Comment) {
				w.fail("private", "%s is not in %s and reads the comment %q", who, w.groupName(e.group), d.Comment)
			}
		}
		if !sees {
			continue
		}
		for _, d := range page.dues {
			e, has := entryOf[d.ID]
			if d.ID == 0 {
				has = false
			}
			covered := page.view.Split.Covers(d.Due) && member(page.view.Split.GroupID)
			mine := has && member(e.group)
			if !owner && !onAccount && !mine && (has || !covered) {
				w.fail("private", "%s sees the due date %s and shares nothing of it", who, w.dueLine(d, exact))
			}
			if has && !member(e.group) && d.Entry != nil {
				w.fail("private", "%s reads the entry of %s: %s", who, w.groupName(e.group), w.dueLine(d, exact))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(w.payments)) {
		if !readable[name] && !rights(w.payments[name].account) && strings.Contains(text, name) {
			i := strings.Index(text, name)
			w.fail("private", "%s reads the transaction %s of %s: %s", who, name, w.names[w.payments[name].by], text[max(0, i-300):min(len(text), i+100)])
		}
	}
}

// walkOp is an operation that a walk can pick. make returns nil when there is nothing to
// do it to.
type walkOp struct {
	name   string
	weight int
	make   func(who money.PersonID, v *walkView) *walkStep
}

func (w *billWalk) operations() []walkOp {
	return []walkOp{
		{"split a bill", 14, w.splitStep},
		{"end a split", 5, w.endSplitStep},
		{"link to the bill", 12, w.linkBillStep},
		{"link to the loan", 16, w.linkLoanStep},
		{"link to an entry left", 14, w.linkEntryStep},
		{"unlink", 16, w.unlinkStep},
		{"mark", 9, func(who money.PersonID, v *walkView) *walkStep { return w.markStep(who, v, true) }},
		{"undo a mark", 6, func(who money.PersonID, v *walkView) *walkStep { return w.markStep(who, v, false) }},
		{"change a due date", 8, w.changeDueStep},
		{"change who paid", 4, w.payerStep},
		{"change percentages", 4, w.portionsStep},
		{"change the bill", 6, w.changeBillStep},
		{"change the loan", 5, w.changeLoanStep},
		{"pick the paying account", 6, w.paidFromStep},
		{"settle a month", 7, w.settleStep},
		{"reopen a month", 9, w.reopenStep},
		{"share an account", 4, w.shareStep},
		{"stop sharing", 3, w.unshareStep},
		{"remove an account", 1, w.removeAccountStep},
		{"remove a due date", 2, w.removeDueStep},
		{"remove an entry left", 5, w.removeEntryStep},
		{"correct an amount", 8, w.correctStep},
		{"correct a date", 4, w.correctDateStep},
		{"change a currency", 1, w.currencyStep},
		{"move the clock", 9, w.clockStep},
		{"change finance days", 2, w.financeDaysStep},
		{"stop the bill", 1, w.stopStep},
		{"make the bill the loan's", 1, w.moveStep},
	}
}

func pick[T any](w *billWalk, from []T) *T {
	if len(from) == 0 {
		return nil
	}
	return &from[w.r.IntN(len(from))]
}

// some returns those that keep holds for.
func some[T any](from []T, keep func(T) bool) (out []T) {
	for _, v := range from {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

// either is one of the two bills, in a walk about the loan mostly that.
func (w *billWalk) either() int64 {
	if w.r.IntN(2) == 0 || w.onLoan && w.r.IntN(2) == 0 {
		return w.loanBill
	}
	return w.bill
}

func (w *billWalk) billName(id int64) string {
	if id == w.bill {
		return "the bill"
	}
	return "the loan"
}

func (d walkDue) at(w *billWalk) string {
	return w.billName(d.bill) + "'s " + d.ScheduledOn.Format(time.DateOnly)
}

// dues are the due dates of both bills that a person sees.
func (v *walkView) dues(p money.PersonID) []walkDue {
	return append(slices.Clone(v.pages[p][v.w.bill].dues), v.pages[p][v.w.loanBill].dues...)
}

// edits reports whether a person can edit an account.
func (w *billWalk) edits(p money.PersonID, account int64) bool {
	return w.scalar(`select count(*) from accounts a where a.id = $1 and a.removed_at is null and (a.owner_id = $2
		or exists (select 1 from account_shares s where s.account_id = a.id and s.person_id = $2 and s.rights = 'edit'))`, account, int64(p)) > 0
}

func (w *billWalk) dollars(account int64) bool {
	return w.scalar(`select count(*) from accounts where id = $1 and currency = 'USD'`, account) == 1
}

// payment adds a charge to a checking account that the person edits, as the bank does.
// Once in four times it takes one that is not linked. nil means no such account.
func (w *billWalk) payment(who money.PersonID, due money.Cents) (name string, p *walkPayment, first func()) {
	if w.r.IntN(4) == 0 {
		free := some(slices.Sorted(maps.Keys(w.payments)), func(n string) bool {
			return w.edits(who, w.payments[n].account) && w.scalar(`select (select count(*) from bill_links where transaction_id = $1)
				+ (select count(*) from payment_links where transaction_id = $1)
				+ (select count(*) from transactions where id = $1 and amount_cents >= 0)`, w.payments[n].id) == 0
		})
		if n := pick(w, free); n != nil {
			return *n, ptr(w.payments[*n]), nil
		}
	}
	accts := some(w.people, func(o money.PersonID) bool { return w.edits(who, w.checking[o]) })
	by := pick(w, accts)
	if by == nil {
		return "", nil, nil
	}
	amount := []money.Cents{due, due, due, due / 2, due / 4, due + 1500, due * 2, due - 1}[w.r.IntN(8)]
	on := w.clk.now().AddDate(0, 0, -[]int{0, 1, 3, 10, 30}[w.r.IntN(5)]).Format(time.DateOnly)
	name = fmt.Sprintf("PAID-%c%02d", w.names[*by][0], len(w.payments)+1)
	p = &walkPayment{account: w.checking[*by], by: *by}
	return name, p, func() {
		p.id = w.tx(p.account, on, -max(amount, 1), name)
		w.payments[name] = *p
		w.log = append(w.log, fmt.Sprintf("   the bank reports %s, %d on %s from %s's checking", name, max(amount, 1), on, w.names[p.by]))
	}
}

func (w *billWalk) unlinked(who money.PersonID, p *walkPayment) func() error {
	return func() error { return w.svc.Unlink(w.ctx, who, p.id) }
}

func (w *billWalk) groupOf(id int64) walkGroup {
	i := slices.IndexFunc(w.groups, func(g walkGroup) bool { return g.id == id })
	if i < 0 {
		return walkGroup{name: "nobody"}
	}
	return w.groups[i]
}

func (w *billWalk) splitStep(who money.PersonID, v *walkView) *walkStep {
	id := w.either()
	page, sees := v.pages[who][id]
	if !sees {
		return nil
	}
	g := w.groups[w.r.IntN(2)]
	payer := *pick(w, g.members)
	in := splits.SplitInput{GroupID: g.id, BillTypeID: g.billType, Payer: payer}
	if w.r.IntN(2) == 0 {
		in.Portions = []money.Portion{{Person: g.members[0], BP: 5000}, {Person: g.members[1], BP: 5000}}
	}
	running := page.view.Split
	text := fmt.Sprintf("split %s with %s, paid by %s", w.billName(id), g.name, w.names[payer])
	if running != nil {
		text += ", now with " + w.groupName(running.GroupID)
	}
	// Any due date that the answer takes starts the split.
	starts := []time.Time{}
	for _, d := range page.dues {
		starts = append(starts, d.ScheduledOn)
	}
	if running != nil {
		starts = append(starts, running.FromOn)
	}
	if len(starts) == 0 {
		return nil
	}
	w.r.Shuffle(len(starts), func(a, b int) { starts[a], starts[b] = starts[b], starts[a] })
	s := &walkStep{text: text, offered: page.view.Can.Split && g.has(who)}
	if running != nil && running.GroupID != g.id {
		// Only the owner moves a split to another group (section 4).
		s.offered = s.offered && who == page.view.Owner
		// Only US dollars can be split (section 4), and a stopped bill can have nothing left
		// to share. The split that runs can still be changed then.
		from := w.scalar(`select coalesce(paid_from_account_id, 0) from bills where id = $1`, id)
		s.offered = s.offered && page.view.Schedule.StoppedOn == nil && (from == 0 || w.dollars(from))
	}
	// An entry has one payer, who is in the group (section 4, settling). A due date that is
	// paid otherwise cannot be shared.
	for _, d := range v.owned(id) {
		for _, l := range d.links {
			s.offered = s.offered && l.name != "" && w.payments[l.name].by == w.payments[d.links[0].name].by && g.has(w.payments[l.name].by)
		}
	}
	from := starts[0]
	s.act = func() (err error) {
		for _, from = range starts {
			in.FromOn = from
			if _, err = w.svc.SplitBill(w.ctx, who, id, in); err == nil {
				w.log[len(w.log)-1] += " from " + from.Format(time.DateOnly)
				return nil
			}
		}
		return err
	}
	// An ended split keeps its paid entries, so only one that covers nothing paid leaves
	// the state before.
	if running == nil && !slices.ContainsFunc(v.owned(id), walkDue.paid) {
		s.undo = func() error {
			_, err := w.svc.EndBillSplit(w.ctx, who, id)
			return err
		}
	}
	return s
}

func (w *billWalk) endSplitStep(who money.PersonID, v *walkView) *walkStep {
	id := w.either()
	page, sees := v.pages[who][id]
	if !sees || page.view.Split == nil {
		return nil
	}
	group := page.view.Split.GroupID
	return &walkStep{text: fmt.Sprintf("end the split of %s with %s", w.billName(id), w.groupName(group)), offered: page.view.Can.EndSplit,
		still: true,
		act: func() error {
			_, err := w.svc.EndBillSplit(w.ctx, who, id)
			return err
		},
		then: func(before, after *walkView) {
			for _, k := range slices.Sorted(maps.Keys(before.entries)) {
				was, now := before.entries[k], after.entries[k]
				if was.bill != id || was.group != group || !was.live {
					continue
				}
				keeps := was.actual != nil
				for _, m := range before.months[group] {
					keeps = keeps || m.Settled != nil && m.Month == months.Of(was.month)
				}
				if keeps != now.live {
					w.fail("kept", "the split with %s ended, and its entry of %s with %s is there: %v", w.groupName(group), was.on.Format(time.DateOnly), centsText(was.actual), now.live)
				}
			}
		}}
}

func (w *billWalk) linkBillStep(who money.PersonID, v *walkView) *walkStep {
	page := v.pages[who][w.bill]
	d := pick(w, page.dues)
	if d == nil || d.Expected == nil {
		return nil
	}
	name, p, first := w.payment(who, *d.Expected)
	if p == nil {
		return nil
	}
	s := &walkStep{text: fmt.Sprintf("link %s to %s", name, d.at(w)), first: first,
		act: func() error { return w.svc.LinkToDue(w.ctx, who, p.id, w.bill, d.ScheduledOn) }}
	open := !d.paid() && !d.Settled
	same := !slices.ContainsFunc(d.links, func(l walkLink) bool { return w.payments[l.name].by != p.by })
	usd := d.Currency == "USD" && w.dollars(p.account)
	switch group := w.groupOf(w.sharedBy(*d, page)); {
	case d.EntryHidden:
	case group.id != 0:
		s.offered = open && same && usd && group.has(who) && group.has(p.by) && page.view.Rights.See
	default:
		s.offered = open && usd && page.view.Rights.Edit
	}
	// The last unlink opens a due date that was closed or had a typed amount (section 4).
	if !d.paid() || len(d.Links) > 0 {
		s.undo = w.unlinked(who, p)
	}
	return s
}

// sharedBy is the group that shares a due date, 0 for none.
func (w *billWalk) sharedBy(d walkDue, page walkPage) int64 {
	if d.Entry != nil {
		return d.Entry.GroupID
	}
	if page.view.Split.Covers(d.Due) {
		return page.view.Split.GroupID
	}
	return 0
}

func (w *billWalk) linkLoanStep(who money.PersonID, v *walkView) *walkStep {
	if v.due == nil && w.r.IntN(4) > 0 {
		return nil
	}
	due := mortgagePayment
	if d := pick(w, v.due); d != nil && d.Amount > 0 {
		due = d.Amount
	}
	name, p, first := w.payment(who, due)
	if p == nil {
		return nil
	}
	s := &walkStep{text: "link to the loan " + name, by: p.by, first: first, undo: w.unlinked(who, p),
		act: func() error { return w.svc.LinkPayment(w.ctx, who, p.id, w.loan, nil) }}
	// The payer of every due date it can pay is in its group.
	s.offered = w.edits(who, w.loan) && w.dollars(w.loan) && w.dollars(p.account)
	for _, d := range v.owned(w.loanBill) {
		if g := w.groupOf(w.sharedBy(d, v.pages[w.jordan][w.loanBill])); g.id != 0 && !g.has(p.by) {
			s.offered = false
		}
		for _, l := range d.links {
			s.offered = s.offered && (d.paid() || w.payments[l.name].by == p.by)
		}
	}
	return s
}

func (w *billWalk) linkEntryStep(who money.PersonID, _ *walkView) *walkStep {
	list, err := w.svc.EntriesToLink(w.ctx, who)
	w.read("the entries to link", err)
	e := pick(w, list)
	if e == nil || e.Expected == nil {
		return nil
	}
	name, p, first := w.payment(who, *e.Expected)
	if p == nil {
		return nil
	}
	return &walkStep{first: first, text: fmt.Sprintf("link %s to the entry %s left of %s", name, e.GroupName, e.On.Format(time.DateOnly)),
		offered: w.groupOf(e.GroupID).has(p.by) && w.dollars(p.account), undo: w.unlinked(who, p),
		act: func() error { return w.svc.LinkToEntry(w.ctx, who, p.id, e.GroupID, e.EntryID) }}
}

// left reports whether a due date has an entry that an ended split kept.
func (w *billWalk) left(d walkDue) bool {
	return w.scalar(`select count(*) from split_entries e where e.bill_due_id = $1 and e.deleted_at is null and not exists (
		select 1 from bill_splits s where s.bill_id = $2 and s.group_id = e.group_id and s.ended_on is null)`, d.ID, d.bill) > 0
}

func (w *billWalk) unlinkStep(who money.PersonID, v *walkView) *walkStep {
	type linked struct {
		d    walkDue
		name string
	}
	var all []linked
	for _, id := range []int64{w.bill, w.loanBill} {
		for _, d := range v.owned(id) {
			for _, l := range d.links {
				all = append(all, linked{d, l.name})
			}
		}
	}
	if ours := some(all, func(l linked) bool { return l.d.bill == w.loanBill }); w.onLoan && len(ours) > 0 && w.r.IntN(4) > 0 {
		all = ours
	}
	// Half of the time it is one that an ended split kept, when there is any.
	if left := some(all, func(l linked) bool { return w.left(l.d) }); len(left) > 0 && w.r.IntN(2) == 0 {
		all = left
	}
	l := pick(w, all)
	if l == nil {
		return nil
	}
	p := w.payments[l.name]
	d := l.d
	s := &walkStep{text: fmt.Sprintf("unlink from %s %s", d.at(w), l.name), act: w.unlinked(who, &p)}
	page := v.pages[who][d.bill]
	for _, o := range page.dues {
		for _, k := range o.links {
			if o.ID == d.ID && k.name == l.name && k.TransactionID != nil && !o.Settled {
				s.offered = d.bill == w.loanBill || w.sharedBy(o, page) != 0 && w.groupOf(w.sharedBy(o, page)).has(who) || w.sharedBy(o, page) == 0 && page.view.Rights.Edit
			}
		}
	}
	if d.bill == w.loanBill {
		// A payment linked again can count for nobody (section 4, accepted limits).
		s.by = p.by
		return s
	}
	// An entry of a split that ended goes with its last transaction (section 4). An account
	// in another currency pays no bill in US dollars (section 9).
	if running := v.pages[w.jordan][w.bill].view.Split; !w.dollars(p.account) {
		return s
	} else if d.Entry == nil && !d.EntryHidden || running != nil && d.Entry != nil && running.GroupID == d.Entry.GroupID && running.Covers(d.Due) {
		s.undo = func() error { return w.svc.LinkToDue(w.ctx, who, p.id, w.bill, d.ScheduledOn) }
	}
	return s
}

func (w *billWalk) markStep(who money.PersonID, v *walkView, mark bool) *walkStep {
	of := w.either()
	d := pick(w, some(v.dues(who), func(d walkDue) bool {
		return (d.Status == accounts.BillClosed) != mark && (d.bill == of || !w.onLoan) && (d.Can.Handle || w.r.IntN(5) == 0)
	}))
	if d == nil {
		return nil
	}
	set := func(to bool) func() error {
		return func() error {
			switch {
			case d.bill == w.bill:
				_, err := w.svc.UpdateDue(w.ctx, who, w.bill, d.ScheduledOn, accounts.DueInput{Closed: &to})
				return err
			case to:
				return w.svc.MarkHandled(w.ctx, who, w.loan, d.On, accounts.DueItem{})
			default:
				return w.svc.UnmarkHandled(w.ctx, who, w.loan, d.On, accounts.DueItem{})
			}
		}
	}
	s := &walkStep{text: "mark Paid another way " + d.at(w), offered: d.Can.Handle, act: set(mark)}
	if !mark {
		s.text = "undo Paid another way " + d.at(w)
	}
	// Opening a due date takes a typed amount with it, and the entry that an ended split kept.
	running := v.pages[w.jordan][w.loanBill].view.Split
	kept := !mark && (d.EntryHidden || d.Entry != nil && (running == nil || running.GroupID != d.Entry.GroupID || !running.Covers(d.Due)))
	if d.bill == w.loanBill && !kept || d.bill == w.bill && d.Actual == nil {
		s.undo = set(!mark)
	}
	return s
}

func (w *billWalk) changeDueStep(who money.PersonID, v *walkView) *walkStep {
	d := pick(w, some(v.dues(who), func(d walkDue) bool { return d.Can.Change || w.r.IntN(6) == 0 }))
	if d == nil {
		return nil
	}
	s := &walkStep{offered: d.Can.Change}
	var in, back accounts.DueInput
	switch n := w.r.IntN(6); {
	case n == 0:
		in.Comment, back.Comment = ptr(fmt.Sprintf("note%d-%d", d.ScheduledOn.Unix(), w.r.IntN(1000))), ptr(d.Comment)
		s.text, s.still = "comment on "+d.at(w), true
	case n <= 2:
		on := d.On.AddDate(0, 0, []int{-20, -4, 3, 9, 33}[w.r.IntN(5)])
		in.On, back.On = &on, ptr(d.On)
		s.text, s.offered, s.unsure = fmt.Sprintf("move %s to %s", d.at(w), on.Format(time.DateOnly)), false, d.Can.Change // a day can be taken
	case n <= 4 && d.Expected != nil:
		in.Expected, back.Expected = ptr(*d.Expected+money.Cents(100*(1+w.r.IntN(50)))), d.Expected
		s.text = fmt.Sprintf("expect %d for %s", *in.Expected, d.at(w))
	default:
		in.Actual, back.ClearActual = ptr[money.Cents](9000+money.Cents(w.r.IntN(9000))), ptr(true)
		s.text = fmt.Sprintf("type %d as paid for %s", *in.Actual, d.at(w))
		s.offered = s.offered && len(d.Links) == 0
		if d.paid() {
			back.ClearActual, back.Actual = nil, d.Actual
		}
	}
	change := func(in accounts.DueInput) func() error {
		return func() error {
			_, err := w.svc.UpdateDue(w.ctx, who, d.bill, d.ScheduledOn, in)
			return err
		}
	}
	s.act = change(in)
	if d.Status != accounts.BillClosed {
		s.undo = change(back)
	}
	// A new date moves the entry to the first open month (money rules, month assignment).
	if in.On != nil {
		s.loose = anyMonth
	}
	return s
}

func (w *billWalk) payerStep(who money.PersonID, v *walkView) *walkStep {
	d := pick(w, some(v.dues(who), func(d walkDue) bool { return d.Entry != nil && (d.Can.Payer || w.r.IntN(6) == 0) }))
	if d == nil {
		return nil
	}
	g := w.groupOf(d.Entry.GroupID)
	to := g.members[0]
	if d.Entry.Payer == to {
		to = g.members[1]
	}
	set := func(p money.PersonID) func() error {
		return func() error {
			_, err := w.svc.UpdateDue(w.ctx, who, d.bill, d.ScheduledOn, accounts.DueInput{Split: splits.EntryChange{Payer: &p}})
			return err
		}
	}
	return &walkStep{text: fmt.Sprintf("say that %s pays %s", w.names[to], d.at(w)), offered: d.Can.Payer, act: set(to), undo: set(d.Entry.Payer)}
}

func (w *billWalk) portionsStep(who money.PersonID, v *walkView) *walkStep {
	d := pick(w, some(v.dues(who), func(d walkDue) bool { return d.Entry != nil && (d.Can.Percentages || w.r.IntN(6) == 0) }))
	if d == nil {
		return nil
	}
	g := w.groupOf(d.Entry.GroupID)
	bp := money.BasisPoints(1 + w.r.Int32N(9999))
	set := func(p []money.Portion) func() error {
		return func() error {
			_, err := w.svc.UpdateDue(w.ctx, who, d.bill, d.ScheduledOn, accounts.DueInput{Split: splits.EntryChange{Portions: p}})
			return err
		}
	}
	return &walkStep{text: fmt.Sprintf("give %s %d of %s", w.names[g.members[0]], bp, d.at(w)), offered: d.Can.Percentages, entry: d.Entry.ID,
		act:  set([]money.Portion{{Person: g.members[0], BP: bp}, {Person: g.members[1], BP: money.Whole - bp}}),
		undo: set(d.Entry.Portions)}
}

// pastStay returns the check that a change left the past and paid due dates of a bill.
func (w *billWalk) pastStay(id int64) func(before, after *walkView) {
	today := w.clk.now().Truncate(24 * time.Hour)
	return func(before, after *walkView) {
		now := map[string]string{}
		line := func(d walkDue) string {
			return fmt.Sprintf("%s %s %s", d.On.Format(time.DateOnly), centsText(d.Expected), d.Status)
		}
		for _, d := range after.owned(id) {
			now[d.key()] = line(d)
		}
		for _, d := range before.owned(id) {
			if before.automatic() == after.automatic() && (d.On.Before(today) || d.paid() && id == w.bill) && now[d.key()] != line(d) {
				w.fail("past", "%s was %q and is %q", d.at(w), line(d), now[d.key()])
			}
		}
	}
}

func (w *billWalk) changeBillStep(who money.PersonID, v *walkView) *walkStep {
	page, sees := v.pages[who][w.bill]
	if !sees || page.view.Expected == nil {
		return nil
	}
	in := accounts.BillInput{Name: page.view.Name, Expected: *page.view.Expected, FirstOn: page.view.Schedule.First, Repeat: page.view.Schedule.Repeat, PaidFrom: page.view.PaidFrom}
	set := func(in accounts.BillInput) func() error {
		return func() error { return second(w.update(who, w.bill, in)) }
	}
	s := &walkStep{then: w.pastStay(w.bill)}
	if w.r.IntN(2) == 0 {
		was := in.Expected
		in.Expected += money.Cents(100 * (w.r.IntN(60) - 20))
		s.text, s.offered = fmt.Sprintf("change the amount of the bill to %d", in.Expected), page.view.Can.Change
		// The unpaid due dates to come all take the amount, also one with an amount of its own.
		if today := w.clk.now().Truncate(24 * time.Hour); !slices.ContainsFunc(v.owned(w.bill), func(d walkDue) bool {
			return !d.paid() && !d.On.Before(today) && (d.Expected == nil || *d.Expected != was)
		}) {
			back := in
			back.Expected = was
			s.undo = set(back)
		}
	} else {
		in.FirstOn = w.clk.now().Truncate(24*time.Hour).AddDate(0, 0, w.r.IntN(40)-3)
		s.text, s.unsure = "move the bill's dates to "+in.FirstOn.Format(time.DateOnly), page.view.Can.Change // an entry can be in the way
	}
	s.act = set(in)
	return s
}

func (w *billWalk) changeLoanStep(who money.PersonID, v *walkView) *walkStep {
	if v.due == nil {
		return nil
	}
	was := w.details()
	if was == nil {
		return nil
	}
	in := *was
	// A new date puts an unpaid entry in the first open month from that date on (money rules).
	s := &walkStep{offered: w.edits(who, w.loan), then: w.pastStay(w.loanBill), loose: unpaidMonth}
	if w.r.IntN(2) == 0 {
		in.PaymentCents = ptr(*was.PaymentCents + money.Cents(1000*(w.r.IntN(30)-10)))
		s.text = fmt.Sprintf("change the loan's payment to %d", *in.PaymentCents)
	} else {
		in.DueDay = 1 + w.r.IntN(28)
		s.text = fmt.Sprintf("change the loan's due day to %d", in.DueDay)
	}
	s.act = func() error { return w.svc.SetDetails(w.ctx, who, w.loan, in) }
	s.undo = func() error { return w.svc.SetDetails(w.ctx, who, w.loan, *was) } // the changes of one day are one (section 8)
	return s
}

// details are those of the loan, nil once it is removed.
func (w *billWalk) details() *accounts.Details {
	d, err := w.svc.Details(w.ctx, w.jordan, w.loan)
	if isNotFound(err) {
		return nil
	}
	w.read("the loan's details", err)
	return d
}

func (w *billWalk) paidFromStep(who money.PersonID, v *walkView) *walkStep {
	id := w.either()
	page, sees := v.pages[who][id]
	if !sees || page.view.Split == nil {
		return nil
	}
	to := w.checking[*pick(w, w.people)]
	return &walkStep{text: fmt.Sprintf("pay %s from account %d", w.billName(id), to), still: true,
		offered: page.view.Can.PickPaidFrom && page.view.Split.Payer == who && w.edits(who, to) && w.dollars(to),
		act:     func() error { return w.svc.SetSplitPaidFrom(w.ctx, who, id, &to) }}
}

func (w *billWalk) settleStep(who money.PersonID, v *walkView) *walkStep {
	g := w.groups[w.r.IntN(2)]
	m := pick(w, some(v.months[g.id], func(m splits.MonthView) bool { return m.CanSettle || m.Settled == nil && w.r.IntN(4) == 0 }))
	if m == nil {
		return nil
	}
	return &walkStep{text: fmt.Sprintf("settle %s of %s", m.Month, g.name), offered: m.CanSettle && g.has(who), loose: unpaidMonth,
		act:  func() error { return second(w.sp.SettleMonth(w.ctx, who, g.id, m.Month, m.Version)) },
		undo: func() error { return second(w.sp.ReopenMonth(w.ctx, who, g.id, m.Month)) }}
}

func (w *billWalk) reopenStep(who money.PersonID, v *walkView) *walkStep {
	g := w.groups[w.r.IntN(2)]
	m := pick(w, some(v.months[g.id], func(m splits.MonthView) bool { return m.Settled != nil }))
	if m == nil {
		return nil
	}
	return &walkStep{text: fmt.Sprintf("reopen %s of %s", m.Month, g.name), offered: m.CanReopen && g.has(who),
		act: func() error { return second(w.sp.ReopenMonth(w.ctx, who, g.id, m.Month)) }}
}

// accounts are the loan and the three checking accounts that are left.
func (w *billWalk) accounts() []int64 {
	return some([]int64{w.loan, w.checking[w.jordan], w.checking[w.casey], w.checking[w.riley]},
		func(id int64) bool {
			return w.scalar(`select count(*) from accounts where id = $1 and removed_at is null`, id) == 1
		})
}

func (w *billWalk) accountName(id int64) string {
	for p, a := range w.checking {
		if a == id {
			return w.names[p] + "'s checking"
		}
	}
	return "the loan"
}

func (w *billWalk) shareStep(who money.PersonID, _ *walkView) *walkStep {
	id := pick(w, w.accounts())
	with := *pick(w, w.people)
	if id == nil || with == who {
		return nil
	}
	right := []accounts.Rights{accounts.RightsView, accounts.RightsEdit, accounts.RightsEdit}[w.r.IntN(3)]
	s := &walkStep{text: fmt.Sprintf("share %s with %s to %s", w.accountName(*id), w.names[with], right), still: true,
		offered: w.scalar(`select count(*) from accounts where id = $1 and owner_id = $2`, *id, int64(who)) == 1,
		act:     func() error { return w.svc.Share(w.ctx, who, *id, with, right) }}
	if w.scalar(`select count(*) from account_shares where account_id = $1 and person_id = $2`, *id, int64(with)) == 0 {
		s.undo = func() error { return w.svc.Share(w.ctx, who, *id, with, "") }
	}
	return s
}

func (w *billWalk) unshareStep(who money.PersonID, _ *walkView) *walkStep {
	type share struct {
		account     int64
		owner, with money.PersonID
	}
	var all []share
	for _, id := range w.accounts() {
		owner := money.PersonID(w.scalar(`select owner_id from accounts where id = $1`, id))
		for _, p := range w.people {
			if w.scalar(`select count(*) from account_shares where account_id = $1 and person_id = $2`, id, int64(p)) == 1 {
				all = append(all, share{id, owner, p})
			}
		}
	}
	a := pick(w, all)
	if a == nil {
		return nil
	}
	return &walkStep{text: fmt.Sprintf("stop sharing %s with %s", w.accountName(a.account), w.names[a.with]), still: true, offered: a.owner == who,
		act: func() error { return w.svc.Share(w.ctx, who, a.account, a.with, "") }}
}

func (w *billWalk) removeAccountStep(who money.PersonID, _ *walkView) *walkStep {
	id := pick(w, w.accounts())
	if id == nil {
		return nil
	}
	return &walkStep{text: "remove " + w.accountName(*id), still: true, // what a person paid stays theirs, also of a loan
		offered: w.scalar(`select count(*) from accounts where id = $1 and owner_id = $2`, *id, int64(who)) == 1,
		act:     func() error { return w.svc.RemoveAccount(w.ctx, who, *id) }}
}

func (w *billWalk) removeDueStep(who money.PersonID, v *walkView) *walkStep {
	d := pick(w, some(v.pages[who][w.bill].dues, func(d walkDue) bool { return d.Can.Remove || w.r.IntN(6) == 0 }))
	if d == nil {
		return nil
	}
	return &walkStep{text: "remove " + d.at(w), offered: d.Can.Remove, still: true,
		act: func() error {
			err := w.svc.RemoveDue(w.ctx, who, w.bill, d.ScheduledOn)
			if err == nil {
				w.removed[d.key()] = true
			}
			return err
		}}
}

func (w *billWalk) removeEntryStep(who money.PersonID, v *walkView) *walkStep {
	var ids []int64
	for _, id := range slices.Sorted(maps.Keys(v.entries)) {
		if e := v.entries[id]; e.live && (w.r.IntN(6) == 0 || w.left(walkDue{BillDue: accounts.BillDue{Due: bills.Due{ID: e.due}}, bill: e.bill})) {
			ids = append(ids, id)
		}
	}
	id := pick(w, ids)
	if id == nil {
		return nil
	}
	e := v.entries[*id]
	s := &walkStep{text: fmt.Sprintf("remove the entry of %s from %s", e.on.Format(time.DateOnly), w.groupName(e.group)),
		act: func() error { return w.svc.RemoveEntry(w.ctx, who, e.group, e.id) },
		then: func(_, after *walkView) {
			for _, o := range after.entries {
				if o.live && o.due == e.due {
					w.fail("kept", "a member removed the entry of %s, and %s has it", e.on.Format(time.DateOnly), w.groupName(o.group))
				}
			}
		}}
	if w.groupOf(e.group).has(who) {
		got, err := w.svc.ReadEntry(w.ctx, who, e.group, e.id)
		w.read("the entry", err)
		s.offered = got.Can.Remove
	}
	return s
}

// bank gives a transaction what the bank says now, and lets what it is linked to follow,
// as a sync does.
func (w *billWalk) bank(id int64, column string, to any) func() error {
	return func() error {
		w.exec(`update transactions set `+column+` = $2 where id = $1`, id, to)
		w.svc.FollowCorrections(w.ctx)
		_, err := w.sp.GenerateDue(w.ctx)
		return err
	}
}

// reported is a payment that the bank can still correct.
func (w *billWalk) reported() string {
	all := some(slices.Sorted(maps.Keys(w.payments)), func(n string) bool {
		return w.scalar(`select count(*) from transactions where id = $1`, w.payments[n].id) == 1
	})
	if ours := some(all, func(n string) bool { return w.payerOnLoan(w.payments[n]) != 0 }); w.onLoan && len(ours) > 0 {
		all = ours
	}
	name := pick(w, all)
	if name == nil {
		return ""
	}
	return *name
}

func (w *billWalk) correctStep(_ money.PersonID, _ *walkView) *walkStep {
	name := w.reported()
	if name == "" {
		return nil
	}
	p := w.payments[name]
	was := w.scalar(`select amount_cents from transactions where id = $1`, p.id)
	to := []int64{was - 1, was + 1, was / 2, was * 2, was - 2500, -13840, -int64(mortgagePayment)}[w.r.IntN(7)]
	if w.r.IntN(8) == 0 {
		to = -was // no longer money out
	}
	if to == 0 || to == was {
		return nil
	}
	s := &walkStep{text: fmt.Sprintf("the bank corrects %d to %d for %s", -was, -to, name), offered: true, by: w.payerOnLoan(p), act: w.bank(p.id, "amount_cents", to)}
	// On a loan, a payment corrected twice can stay where it went (section 4, accepted limits).
	if s.by == 0 && to < 0 && was < 0 {
		s.undo = w.bank(p.id, "amount_cents", was)
	}
	return s
}

// payerOnLoan is who made a payment of the loan, 0 for any other transaction.
func (w *billWalk) payerOnLoan(p walkPayment) money.PersonID {
	if w.scalar(`select count(*) from payment_links where transaction_id = $1`, p.id) == 0 {
		return 0
	}
	return p.by
}

func (w *billWalk) correctDateStep(_ money.PersonID, _ *walkView) *walkStep {
	name := w.reported()
	if name == "" {
		return nil
	}
	p := w.payments[name]
	on := w.clk.now().Truncate(24*time.Hour).AddDate(0, 0, -w.r.IntN(45))
	return &walkStep{text: fmt.Sprintf("the bank corrects the date to %s for %s", on.Format(time.DateOnly), name), offered: true, by: w.payerOnLoan(p), act: w.bank(p.id, "posted_on", on)}
}

func (w *billWalk) currencyStep(_ money.PersonID, _ *walkView) *walkStep {
	id := pick(w, w.accounts())
	if id == nil {
		return nil
	}
	to := "EUR"
	if !w.dollars(*id) {
		to = "USD"
	}
	return &walkStep{text: fmt.Sprintf("the bank says that %s is in %s", w.accountName(*id), to), offered: true, act: func() error {
		w.exec(`update accounts set currency = $2 where id = $1`, *id, to)
		w.svc.FollowCorrections(w.ctx)
		_, err := w.sp.GenerateDue(w.ctx)
		return err
	}}
}

func (w *billWalk) clockStep(_ money.PersonID, _ *walkView) *walkStep {
	to := w.clk.now().AddDate(0, 0, []int{1, 3, 6, 12, 25}[w.r.IntN(5)])
	return &walkStep{text: "it is " + to.Format(time.DateOnly), offered: true, act: func() error {
		w.clk.set(to)
		_, err := w.sp.GenerateDue(w.ctx)
		w.svc.FollowCorrections(w.ctx)
		return err
	}}
}

func (w *billWalk) financeDaysStep(who money.PersonID, _ *walkView) *walkStep {
	to := [][]int{{1}, {1, 15}, {10}, {5, 20}, {28}, {}}[w.r.IntN(6)]
	return &walkStep{text: fmt.Sprintf("set the finance days to %v", to), offered: true, act: func() error { return w.svc.SetFinanceDays(w.ctx, who, to) }}
}

func (w *billWalk) stopStep(who money.PersonID, v *walkView) *walkStep {
	page, sees := v.pages[who][w.bill]
	if !sees {
		return nil
	}
	return &walkStep{text: "stop the bill", offered: page.view.Can.Stop, then: w.pastStay(w.bill),
		act: func() error { return w.svc.StopBill(w.ctx, who, w.bill) }}
}

func (w *billWalk) moveStep(who money.PersonID, v *walkView) *walkStep {
	page, sees := v.pages[who][w.bill]
	if !sees || v.due == nil {
		return nil
	}
	return &walkStep{text: "say that the bill is a loan payment",
		offered: page.view.Can.MoveToAccount && slices.ContainsFunc(page.view.MoveTo, func(a accounts.Account) bool { return a.ID == w.loan }),
		act:     func() error { return second(w.svc.MoveBillToAccount(w.ctx, who, w.bill, w.loan)) },
		then: func(_, after *walkView) {
			// The loan's due date is Paid another way in a month that stays on the bill.
			for _, d := range after.owned(w.bill) {
				for _, o := range after.owned(w.loanBill) {
					if months.Of(o.ScheduledOn) == months.Of(d.ScheduledOn) && o.Status != accounts.BillClosed {
						w.fail("once", "the bill keeps %s, and the loan has %s", w.dueLine(d, exact), w.dueLine(o, exact))
					}
				}
			}
		}}
}
