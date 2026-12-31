package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ReignBock/myfi/internal/api/apitest"
	"github.com/ReignBock/myfi/internal/money"
)

type billDueBody struct {
	ScheduledOn  string `json:"scheduledOn"`
	DueOn        string `json:"dueOn"`
	Expected     *int64 `json:"expectedCents"`
	Actual       *int64 `json:"actualCents"`
	Left         int64  `json:"leftCents"`
	Status       string `json:"status"`
	Comment      string `json:"comment"`
	Transactions []struct {
		PostedOn      string  `json:"postedOn"`
		Amount        int64   `json:"amountCents"`
		Description   *string `json:"description"`
		AccountName   *string `json:"accountName"`
		TransactionID *int64  `json:"transactionId"`
	} `json:"transactions"`
	Entry   *entryBody      `json:"entry"`
	Settled bool            `json:"settled"`
	Payoff  *bool           `json:"payoff"`
	Can     map[string]bool `json:"can"`
}

type entryBody struct {
	EntryID  int64  `json:"entryId"`
	Name     string `json:"name"`
	PayerID  int64  `json:"payerId"`
	Month    string `json:"month"`
	Actual   *int64 `json:"actualCents"`
	Portions []struct {
		PersonID int64 `json:"personId"`
		BP       int   `json:"bp"`
	} `json:"portions"`
}

type oneBillBody struct {
	OwnerName    string  `json:"ownerName"`
	ID           int64   `json:"id"`
	Revision     int64   `json:"revision"`
	Kind         string  `json:"kind"`
	Name         string  `json:"name"`
	NameHidden   bool    `json:"nameHidden"`
	Expected     *int64  `json:"expectedCents"`
	Repeat       *string `json:"repeat"`
	FirstOn      *string `json:"firstOn"`
	StoppedOn    *string `json:"stoppedOn"`
	AccountID    *int64  `json:"accountId"`
	PaidFrom     *int64  `json:"paidFromAccountId"`
	PaidFromName *string `json:"paidFromName"`
	Split        *struct {
		GroupID   int64  `json:"groupId"`
		GroupName string `json:"groupName"`
		PayerID   int64  `json:"payerId"`
		FromOn    string `json:"fromOn"`
	} `json:"split"`
	Currency      string          `json:"currency"`
	DueCurrencies []string        `json:"dueCurrencies"`
	Finished      bool            `json:"finished"`
	Next          *billDueBody    `json:"next"`
	OverdueCount  int             `json:"overdueCount"`
	Overdue       int64           `json:"overdueCents"`
	LeftThisMonth int64           `json:"leftThisMonthCents"`
	Can           map[string]bool `json:"can"`
	MoveTo        []struct {
		ID   int64  `json:"id"`
		Name string `json:"shownName"`
	} `json:"moveTo"`
	Dues   []billDueBody `json:"dues"`
	People []struct {
		Name string `json:"name"`
	} `json:"people"`
}

// phoneBill returns the fields given over those of a $65 monthly bill due 2026-11-20.
func phoneBill(over map[string]any) map[string]any {
	out := map[string]any{"name": "Phone", "expectedCents": 6500, "firstOn": "2026-11-20", "repeat": "monthly"}
	for k, v := range over {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// newBill adds a bill of who's through the API.
func newBill(t *testing.T, e *apitest.Env, who money.PersonID, in map[string]any) oneBillBody {
	t.Helper()
	res := e.As(who).Do("POST", at("/bills"), in)
	wantStatus(t, res, 201)
	var b oneBillBody
	res.Decode(&b)
	return b
}

// paidBill is a bill due once that payer paid, split by the bill type.
func paidBill(group, billType int64, payer money.PersonID, name, on string, cents int64) map[string]any {
	return map[string]any{"name": name, "expectedCents": cents, "actualCents": cents, "firstOn": on, "repeat": "never",
		"split": map[string]any{"groupId": group, "billTypeId": billType, "payerId": int64(payer)}}
}

// billFrom is a bill paid from an account.
func billFrom(account int64, name, on string, cents int64, repeat string) map[string]any {
	return map[string]any{"name": name, "expectedCents": cents, "firstOn": on, "repeat": repeat, "paidFromAccountId": account}
}

func (s linkSetup) splitBody(from string) map[string]any {
	out := map[string]any{"groupId": s.group, "billTypeId": s.billType, "payerId": s.jordan}
	if from != "" {
		out["fromOn"] = from
	}
	return out
}

func (s linkSetup) addBill(t *testing.T, who money.PersonID, over map[string]any) oneBillBody {
	t.Helper()
	res := s.e.As(who).Do("POST", at("/bills"), phoneBill(over))
	wantStatus(t, res, 201)
	var b oneBillBody
	res.Decode(&b)
	return b
}

func (s linkSetup) readBill(t *testing.T, who money.PersonID, id int64) oneBillBody {
	t.Helper()
	res := s.e.As(who).Do("GET", at("/bills/%d", id), nil)
	wantStatus(t, res, 200)
	var b oneBillBody
	res.Decode(&b)
	return b
}

func (s linkSetup) shareAccount(t *testing.T, acct int64, who money.PersonID, rights string) {
	t.Helper()
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/accounts/%d/shares/%d", acct, who), map[string]any{"rights": rights}), 204)
}

// settleMonth settles a month of House.
func (s linkSetup) settleMonth(t *testing.T, month string) {
	t.Helper()
	var m monthBody
	s.e.As(s.jordan).Do("GET", at("/groups/%d/months/%s", s.group, month), nil).Decode(&m)
	wantStatus(t, s.e.As(s.jordan).Do("POST", at("/groups/%d/months/%s/settle", s.group, month), map[string]any{"version": m.Version}), 200)
}

// splitBill adds the $65 bill of Jordan's, paid from Everyday and split with House.
func (s linkSetup) splitBill(t *testing.T, over map[string]any) oneBillBody {
	t.Helper()
	in := map[string]any{"paidFromAccountId": s.everyday, "split": s.splitBody("")}
	maps.Copy(in, over)
	return s.addBill(t, s.jordan, in)
}

// canDo names what a can object allows, in order.
func canDo(can map[string]bool) string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(can)) {
		if can[k] {
			out = append(out, k)
		}
	}
	return strings.Join(out, " ")
}

// TestBillDetailHasTheSummary: reading one bill gives each field that the list gives.
func TestBillDetailHasTheSummary(t *testing.T) {
	s := newLinkSetup(t)
	id := s.addBill(t, s.jordan, map[string]any{"firstOn": "2026-10-31", "paidFromAccountId": s.everyday}).ID
	var list []map[string]any
	s.e.As(s.jordan).Do("GET", at("/bills"), nil).Decode(&list)
	var one map[string]any
	s.e.As(s.jordan).Do("GET", at("/bills/%d", id), nil).Decode(&one)
	i := slices.IndexFunc(list, func(b map[string]any) bool { return b["id"] == float64(id) })
	if i < 0 || list[i]["dueDay"] != 31.0 {
		t.Fatalf("list = %+v", list)
	}
	for field, want := range list[i] {
		if got := one[field]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", field, got, want)
		}
	}
}

func TestBillFlow(t *testing.T) {
	s := newLinkSetup(t)
	b := s.addBill(t, s.jordan, map[string]any{"paidFromAccountId": s.everyday})
	if b.Kind != "bill" || b.Name != "Phone" || *b.Expected != 6500 || *b.Repeat != "monthly" || *b.FirstOn != "2026-11-20" || b.StoppedOn != nil ||
		b.AccountID != nil || *b.PaidFrom != s.everyday || *b.PaidFromName != "Everyday" || b.Split != nil || b.OverdueCount != 0 ||
		b.LeftThisMonth != 6500 || b.Next == nil || b.Next.DueOn != "2026-11-20" || b.Next.Status != "notPaid" ||
		canDo(b.Can) != "change history moveToAccount pickPaidFrom remove split stop" {
		t.Fatalf("added = %+v", b)
	}
	one := at("/bills/%d", b.ID)
	got := s.readBill(t, s.jordan, b.ID)
	if len(got.Dues) != 1 || got.Dues[0].ScheduledOn != "2026-11-20" || got.Dues[0].Left != 6500 || canDo(got.Dues[0].Can) != "change handled remove" ||
		len(got.Dues[0].Transactions) != 0 || len(got.People) != 0 {
		t.Fatalf("read = %+v", got)
	}

	res := s.e.As(s.jordan).Do("PUT", one, phoneBill(map[string]any{"expectedCents": 7000, "revision": got.Revision, "paidFromAccountId": s.everyday}))
	wantStatus(t, res, 200)
	res.Decode(&b)
	if *b.Expected != 7000 || b.Revision <= got.Revision || *b.PaidFrom != s.everyday || *b.Next.Expected != 7000 {
		t.Fatalf("changed = %+v", b)
	}
	res = s.e.As(s.jordan).Do("PATCH", one+"/dues/2026-11-20", map[string]any{"dueOn": "2026-11-22", "actualCents": 6900, "comment": "Cold month"})
	wantStatus(t, res, 200)
	var d billDueBody
	res.Decode(&d)
	if d.ScheduledOn != "2026-11-20" || d.DueOn != "2026-11-22" || *d.Actual != 6900 || d.Status != "paid" || d.Left != 0 || d.Comment != "Cold month" {
		t.Fatalf("due = %+v", d)
	}
	s.e.As(s.jordan).Do("PATCH", one+"/dues/2026-11-20", map[string]any{"clearActual": true}).Decode(&d)
	if d.Status != "notPaid" {
		t.Fatalf("cleared = %+v", d)
	}
	s.e.As(s.jordan).Do("PATCH", one+"/dues/2026-11-20", map[string]any{"handled": true}).Decode(&d)
	if d.Status != "handled" {
		t.Fatalf("handled = %+v", d)
	}
	wantStatus(t, s.e.As(s.jordan).Do("POST", one+"/stop", nil), 204)
	if got = s.readBill(t, s.jordan, b.ID); got.StoppedOn == nil || *got.StoppedOn != "2026-11-15" {
		t.Fatalf("stopped = %+v", got)
	}

	other := s.addBill(t, s.jordan, map[string]any{"name": "Water"})
	var list []oneBillBody
	s.e.As(s.jordan).Do("GET", at("/bills"), nil).Decode(&list)
	if i := slices.IndexFunc(list, func(x oneBillBody) bool { return x.ID == other.ID }); i < 0 || list[i].Dues != nil {
		t.Fatalf("list = %+v", list)
	}
	wantStatus(t, s.e.As(s.jordan).Do("DELETE", at("/bills/%d", other.ID), nil), 204)
	wantStatus(t, s.e.As(s.jordan).Do("GET", at("/bills/%d", other.ID), nil), 404)
}

// TestBillSplitFlow: a person with no accounts shares a bill, and each member
// reads who pays and how much.
func TestBillSplitFlow(t *testing.T) {
	s := newLinkSetup(t)
	split := s.splitBody("")
	split["payerId"] = s.casey
	b := s.addBill(t, s.casey, map[string]any{"split": split, "firstOn": "2026-11-10", "actualCents": 6400})
	if b.Split == nil || b.Split.GroupName != "House" || b.Split.PayerID != int64(s.casey) || b.Split.FromOn != "2026-11-10" || b.PaidFrom != nil {
		t.Fatalf("added = %+v", b)
	}
	got := s.readBill(t, s.jordan, b.ID)
	d := got.Dues[0]
	if d.Entry == nil || d.Entry.Name != "Phone" || d.Entry.Month != "2026-11" || *d.Entry.Actual != 6400 || len(d.Entry.Portions) != 2 || len(got.People) != 2 {
		t.Fatalf("Jordan reads %+v", got)
	}
	one := at("/bills/%d", b.ID)
	res := s.e.As(s.jordan).Do("PATCH", one+"/dues/2026-11-10", map[string]any{"portions": []map[string]any{{"personId": s.jordan, "bp": 2500}, {"personId": s.casey, "bp": 7500}}})
	wantStatus(t, res, 200)
	res.Decode(&d)
	if d.Entry.Portions[0].BP != 2500 {
		t.Fatalf("portions = %+v", d.Entry)
	}
	// The owner's answer to an ended split is the bill, and that of a member who
	// does not see it any longer has no body.
	res = s.e.As(s.jordan).Do("DELETE", one+"/split", nil)
	if res.Status != 204 || len(res.Body) != 0 {
		t.Fatalf("Jordan ends the split: %d %s", res.Status, res.Body)
	}
	wantStatus(t, s.e.As(s.jordan).Do("GET", one, nil), 404)
	var after oneBillBody
	res = s.e.As(s.casey).Do("PUT", one+"/split", s.splitBody("2026-12-01"))
	wantStatus(t, res, 200)
	res.Decode(&after)
	if after.Split == nil || after.Split.PayerID != int64(s.jordan) {
		t.Fatalf("split again = %+v", after)
	}
	wantStatus(t, s.e.As(s.jordan).Do("PUT", one+"/split/paid-from", map[string]any{"paidFromAccountId": s.everyday}), 204)
	if x := s.readBill(t, s.jordan, b.ID); x.PaidFrom == nil || *x.PaidFrom != s.everyday {
		t.Fatalf("the payer reads %+v", x)
	}
	if x := s.readBill(t, s.casey, b.ID); x.PaidFrom != nil || x.PaidFromName != nil {
		t.Fatalf("Casey reads Jordan's account: %+v", x)
	}
	wantStatus(t, s.e.As(s.jordan).Do("PUT", one+"/split/paid-from", map[string]any{"paidFromAccountId": nil}), 204)
	wantProblem(t, s.e.As(s.jordan).Do("PUT", one+"/split/paid-from", map[string]any{}), 400)
	res = s.e.As(s.casey).Do("DELETE", one+"/split", nil)
	wantStatus(t, res, 200)
	after = oneBillBody{}
	res.Decode(&after)
	if after.ID != b.ID || after.Split != nil || after.Name != "Phone" {
		t.Fatalf("ended = %+v", after)
	}
}

// TestBillChangeTakesSight: an editor of the paying account who picks another
// account sees the bill no longer.
func TestBillChangeTakesSight(t *testing.T) {
	s := newLinkSetup(t)
	b := s.addBill(t, s.jordan, map[string]any{"paidFromAccountId": s.everyday})
	s.shareAccount(t, s.everyday, s.riley, "edit")
	var seen oneBillBody
	s.e.As(s.riley).Do("GET", at("/bills/%d", b.ID), nil).Decode(&seen)
	if seen.OwnerName != "Jordan" {
		t.Errorf("Riley picks the account for %q", seen.OwnerName)
	}
	res := s.e.As(s.riley).Do("PUT", at("/bills/%d", b.ID), phoneBill(map[string]any{"revision": b.Revision}))
	if res.Status != 204 || len(res.Body) != 0 {
		t.Fatalf("change = %d %s", res.Status, res.Body)
	}
	wantStatus(t, s.e.As(s.riley).Do("GET", at("/bills/%d", b.ID), nil), 404)
}

// TestBillHiddenNames: someone outside the group who sees the paying account
// reads dates and amounts only.
func TestBillHiddenNames(t *testing.T) {
	s := newLinkSetup(t)
	b := s.splitBill(t, map[string]any{"firstOn": "2026-11-10"})
	wantStatus(t, s.e.As(s.jordan).Do("PATCH", at("/bills/%d/dues/2026-11-10", b.ID), map[string]any{"comment": "Cold month"}), 200)
	wantStatus(t, s.e.As(s.jordan).Do("POST", at("/transactions/%d/links", s.tx), map[string]any{"kind": "bill", "billId": b.ID, "scheduledOn": "2026-11-10"}), 204)
	s.shareAccount(t, s.everyday, s.riley, "view")
	res := s.e.As(s.riley).Do("GET", at("/bills/%d", b.ID), nil)
	wantStatus(t, res, 200)
	var got oneBillBody
	res.Decode(&got)
	if got.Name != "Split bill" || !got.NameHidden || got.Kind != "bill" || got.Repeat != nil || got.FirstOn != nil || got.Split != nil || got.Revision != 0 ||
		canDo(got.Can) != "" || len(got.People) != 0 || len(got.Dues) == 0 || got.Dues[0].Entry != nil || len(got.Dues[0].Transactions) != 0 {
		t.Fatalf("Riley reads %s", res.Body)
	}
	for _, hidden := range []string{"Phone", "House", "Jordan", "Casey", "Cold month", "Electric", "UTILITY"} {
		if bytes.Contains(res.Body, []byte(hidden)) {
			t.Errorf("Riley reads %q in %s", hidden, res.Body)
		}
	}
	if p := wantProblem(t, s.e.As(s.riley).Do("GET", at("/bills/%d/history", b.ID), nil), 403); p.Detail != "Your rights on this bill do not allow this." {
		t.Fatalf("history = %+v", p)
	}
}

// TestBillOfLoan: a member who cannot see a split loan reads its name and the
// shared payments only.
func TestBillOfLoan(t *testing.T) {
	s := newLinkSetup(t)
	setDays(t, s.e, s.jordan, 1, 15)
	loan := carLoan(t, s.e, s.jordan)
	id := scalar(t, s.e, `select id from bills where account_id = $1`, loan)
	mine := s.readBill(t, s.jordan, id)
	if mine.Kind != "loan" || mine.AccountID == nil || *mine.AccountID != loan || canDo(mine.Can) != "autoConfirm history split" || mine.Name != "Car loan" {
		t.Fatalf("Jordan reads %+v", mine)
	}
	wantStatus(t, s.e.As(s.casey).Do("GET", at("/bills/%d", id), nil), 404)
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/bills/%d/split", id), s.splitBody("2026-12-10")), 200)
	res := s.e.As(s.casey).Do("GET", at("/bills/%d", id), nil)
	wantStatus(t, res, 200)
	var got oneBillBody
	res.Decode(&got)
	if got.Name != "Car loan" || got.AccountID != nil || got.Split == nil || *got.FirstOn != "2026-12-10" || got.Dues[0].DueOn != "2026-12-10" {
		t.Fatalf("Casey reads %s", res.Body)
	}
	var raw map[string]any
	if err := json.Unmarshal(res.Body, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"accountId", "balanceCents", "rateBp", "termMonths", "paidFromAccountId", "paidFromName"} {
		if _, ok := raw[k]; ok {
			t.Errorf("Casey reads %s in %s", k, res.Body)
		}
	}
}

func TestMoveBillToAccount(t *testing.T) {
	s := newLinkSetup(t)
	setDays(t, s.e, s.jordan, 1, 15)
	loan := carLoan(t, s.e, s.jordan)
	b := s.addBill(t, s.jordan, map[string]any{"name": "Car payment", "firstOn": "2026-12-10"})
	move := at("/bills/%d/account", b.ID)
	if p := wantProblem(t, s.e.As(s.jordan).Do("POST", move, map[string]any{"accountId": s.visa}), 422); p.Field != "accountId" {
		t.Fatalf("a card = %+v", p)
	}
	res := s.e.As(s.jordan).Do("POST", move, map[string]any{"accountId": loan})
	wantStatus(t, res, 200)
	var got oneBillBody
	res.Decode(&got)
	if got.ID == b.ID || got.Kind != "loan" || *got.AccountID != loan {
		t.Fatalf("moved = %+v", got)
	}
	if old := s.readBill(t, s.jordan, b.ID); old.StoppedOn == nil {
		t.Fatalf("the entered bill = %+v", old)
	}
}

// TestDueOfAMovedBill: an amount due of a month that stays on a bill that moved here says
// so, and taking its mark back answers 409 until that bill is deleted.
func TestDueOfAMovedBill(t *testing.T) {
	s := newLinkSetup(t)
	loan := carLoan(t, s.e, s.jordan)
	scalar(t, s.e, `update accounts set created_at = '2026-10-20T00:00:00Z' where id = $1 returning 0`, loan)
	b := s.addBill(t, s.jordan, map[string]any{"name": "Car payment", "firstOn": "2026-11-10", "repeat": "monthly"})
	wantStatus(t, s.e.As(s.jordan).Do("PATCH", at("/bills/%d/dues/2026-11-10", b.ID), map[string]any{"handled": true}), 200)
	wantStatus(t, s.e.As(s.jordan).Do("POST", at("/bills/%d/account", b.ID), map[string]any{"accountId": loan}), 200)
	var all []dueBody
	s.e.As(s.jordan).Do("GET", at("/accounts/%d/due", loan), nil).Decode(&all)
	if len(all) < 2 || all[0].DueOn[:7] != "2026-11" || !all[0].Handled || all[0].Moved == nil || !*all[0].Moved || all[1].Moved != nil {
		t.Fatalf("due = %+v", all)
	}
	mark := at("/accounts/%d/handled/%s", loan, all[0].DueOn)
	wantProblem(t, s.e.As(s.jordan).Do("DELETE", mark, nil), 409)
	wantStatus(t, s.e.As(s.jordan).Do("PATCH", at("/bills/%d/dues/2026-11-10", b.ID), map[string]any{"handled": false}), 200)
	wantStatus(t, s.e.As(s.jordan).Do("DELETE", at("/bills/%d", b.ID), nil), 204)
	all = nil
	s.e.As(s.jordan).Do("GET", at("/accounts/%d/due", loan), nil).Decode(&all)
	if !all[0].Handled || all[0].Moved != nil {
		t.Fatalf("due after the bill is deleted = %+v", all[0])
	}
	wantStatus(t, s.e.As(s.jordan).Do("DELETE", mark, nil), 204)
}

// TestPreviewUndo: the preview of an undo lists the payments it moves and changes nothing.
// The due date they then pay can be marked again, which puts them back.
func TestPreviewUndo(t *testing.T) {
	s := newLinkSetup(t)
	loan := createManual(t, s.e, s.jordan, "Mortgage", "loan", -25000000, "2026-11-01").ID
	scalar(t, s.e, `update accounts set created_at = '2026-10-20T00:00:00Z' where id = $1 returning 0`, loan)
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/accounts/%d/details", loan), map[string]any{"dueDay": 5, "rateBp": 600, "paymentCents": 10000, "termMonths": 360}), 204)
	handled := at("/accounts/%d/handled/2026-11-05", loan)
	type move struct {
		PostedOn    string   `json:"postedOn"`
		AmountCents int64    `json:"amountCents"`
		Yours       bool     `json:"yours"`
		CountsFor   []string `json:"countsFor"`
	}
	preview := func(who money.PersonID) []move {
		t.Helper()
		res := s.e.As(who).Do("GET", handled, nil)
		wantStatus(t, res, 200)
		if !bytes.HasPrefix(res.Body, []byte("[")) {
			t.Fatalf("preview = %s", res.Body)
		}
		var out []move
		res.Decode(&out)
		return out
	}
	due := func() []dueBody {
		t.Helper()
		var out []dueBody
		s.e.As(s.jordan).Do("GET", at("/accounts/%d/due", loan), nil).Decode(&out)
		return out
	}
	wantStatus(t, s.e.As(s.jordan).Do("POST", handled, map[string]any{}), 204)
	if got := preview(s.jordan); len(got) != 0 {
		t.Fatalf("with no payment = %+v", got)
	}
	s.pay(t, loan, "2026-11-20", 10000)
	before := due()
	got := preview(s.jordan)
	if len(got) != 1 || got[0].PostedOn != "2026-11-20" || got[0].AmountCents != 10000 || !got[0].Yours || !slices.Equal(got[0].CountsFor, []string{"2026-11-05"}) {
		t.Fatalf("preview = %+v", got)
	}
	s.shareAccount(t, loan, s.riley, "view")
	wantProblem(t, s.e.As(s.riley).Do("GET", handled, nil), 403)
	if now := due(); !reflect.DeepEqual(now, before) || !before[0].Handled || !before[1].Covered {
		t.Fatalf("due = %+v, before the preview %+v", now, before)
	}
	wantStatus(t, s.e.As(s.jordan).Do("DELETE", handled, nil), 204)
	if now := due(); now[0].Handled || !now[0].Covered || now[0].Movable == nil || now[1].Covered || now[1].Movable != nil {
		t.Fatalf("after the undo = %+v", now)
	}
	wantStatus(t, s.e.As(s.jordan).Do("POST", handled, map[string]any{}), 204)
	if now := due(); !reflect.DeepEqual(now, before) {
		t.Fatalf("marked again = %+v, want %+v", now, before)
	}
}

func TestBillHistoryEndpoint(t *testing.T) {
	s := newLinkSetup(t)
	b := s.splitBill(t, nil)
	wantStatus(t, s.e.As(s.casey).Do("PATCH", at("/bills/%d/dues/2026-11-20", b.ID), map[string]any{"comment": "Cold month"}), 200)
	type page struct {
		Entries []struct {
			ID     int64          `json:"id"`
			Action string         `json:"action"`
			After  map[string]any `json:"after"`
		} `json:"entries"`
		People []struct {
			Name string `json:"name"`
		} `json:"people"`
		NextBefore *int64 `json:"nextBefore"`
	}
	var one, two page
	res := s.e.As(s.jordan).Do("GET", at("/bills/%d/history?limit=1", b.ID), nil)
	wantStatus(t, res, 200)
	res.Decode(&one)
	if len(one.Entries) != 1 || one.Entries[0].Action != "bill.due" || one.NextBefore == nil || *one.NextBefore != one.Entries[0].ID {
		t.Fatalf("page 1 = %s", res.Body)
	}
	res = s.e.As(s.jordan).Do("GET", at("/bills/%d/history?before=%d", b.ID, *one.NextBefore), nil)
	res.Decode(&two)
	if len(two.Entries) != 1 || two.Entries[0].Action != "bill.added" || two.Entries[0].After["paidFromAccountId"] != float64(s.everyday) ||
		len(two.People) != 2 || two.NextBefore != nil {
		t.Fatalf("page 2 = %s", res.Body)
	}
	res = s.e.As(s.casey).Do("GET", at("/bills/%d/history", b.ID), nil)
	if bytes.Contains(res.Body, []byte("paidFromAccountId")) {
		t.Fatalf("Casey reads Jordan's account: %s", res.Body)
	}
	for q, field := range map[string]string{"limit=0": "limit", "limit=101": "limit", "before=-1": "before"} {
		if p := wantProblem(t, s.e.As(s.jordan).Do("GET", at("/bills/%d/history?%s", b.ID, q), nil), 422); p.Field != field {
			t.Errorf("%s = %+v", q, p)
		}
	}
	// The group's history has the change to its entry, and the new bill.
	var group struct {
		Entries []struct {
			Kind string `json:"kind"`
		} `json:"entries"`
	}
	s.e.As(s.casey).Do("GET", at("/groups/%d/history?limit=20", s.group), nil).Decode(&group)
	if len(group.Entries) < 3 || group.Entries[0].Kind != "bill.updated" || group.Entries[2].Kind != "bill.added" {
		t.Fatalf("group history = %+v", group)
	}
}

// TestBillInAllHistory: a page that ends on a bill's change is read on from there.
func TestBillInAllHistory(t *testing.T) {
	s := newLinkSetup(t)
	scalar(t, s.e, `update accounts set currency = 'EUR' where id = $1 returning 0`, s.everyday)
	b := s.addBill(t, s.jordan, map[string]any{"paidFromAccountId": s.everyday})
	type page struct {
		Entries []struct {
			Source string `json:"source"`
			ID     int64  `json:"id"`
			Bill   *struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"bill"`
			After struct {
				Currency string `json:"currency"`
			} `json:"after"`
		} `json:"entries"`
		NextCursor *string `json:"nextCursor"`
	}
	var one, two page
	s.e.As(s.jordan).Do("GET", at("/history?limit=1"), nil).Decode(&one)
	if len(one.Entries) != 1 || one.Entries[0].Source != "bill" || one.Entries[0].Bill == nil || one.Entries[0].Bill.ID != b.ID ||
		one.Entries[0].Bill.Name != "Phone" || one.Entries[0].After.Currency != "EUR" || one.NextCursor == nil {
		t.Fatalf("page 1 = %+v", one)
	}
	res := s.e.As(s.jordan).Do("GET", at("/history?limit=1&cursor=%s", *one.NextCursor), nil)
	wantStatus(t, res, 200)
	res.Decode(&two)
	if len(two.Entries) != 1 || two.Entries[0].Source == "bill" {
		t.Fatalf("page 2 = %s", res.Body)
	}
}

func TestAddBillFromTransaction(t *testing.T) {
	s := newLinkSetup(t)
	path := at("/transactions/%d/bill", s.tx)
	res := s.e.As(s.jordan).Do("POST", path, phoneBill(map[string]any{"firstOn": "2026-11-10"}))
	wantStatus(t, res, 201)
	var b oneBillBody
	res.Decode(&b)
	got := s.readBill(t, s.jordan, b.ID)
	d := got.Dues[0]
	if *got.PaidFrom != s.everyday || d.Status != "paid" || *d.Actual != 12000 || len(d.Transactions) != 1 || d.Transactions[0].Amount != 12000 ||
		*d.Transactions[0].Description != "UTILITY CO" || *d.Transactions[0].AccountName != "Everyday" || *d.Transactions[0].TransactionID != s.tx {
		t.Fatalf("bill = %+v", got)
	}
	if p := wantProblem(t, s.e.As(s.jordan).Do("POST", path, phoneBill(map[string]any{"firstOn": "2026-11-10"})), 409); p.Detail != "This transaction is already linked." {
		t.Fatalf("again = %+v", p)
	}
}

// TestSplitTransactionEndpoint: the month's row opens the transaction for those
// who see its account, and a bill's row the bill.
func TestSplitTransactionEndpoint(t *testing.T) {
	s := newLinkSetup(t)
	path := at("/transactions/%d/split", s.tx)
	in := map[string]any{"groupId": s.group, "billTypeId": s.billType}
	res := s.e.As(s.jordan).Do("PUT", path, in)
	wantStatus(t, res, 200)
	var entry entryBody
	res.Decode(&entry)
	if entry.Name != "UTILITY CO" || *entry.Actual != 12000 || entry.PayerID != int64(s.jordan) || entry.Month != "2026-11" || len(entry.Portions) != 2 {
		t.Fatalf("split = %s", res.Body)
	}
	bill := s.splitBill(t, nil)
	rows := func(who money.PersonID) map[int64][3]*int64 {
		var m struct {
			Bills []struct {
				ID            int64  `json:"entryId"`
				BillID        *int64 `json:"billId"`
				TransactionID *int64 `json:"transactionId"`
				AccountID     *int64 `json:"accountId"`
			} `json:"bills"`
		}
		s.e.As(who).Do("GET", at("/groups/%d/months/2026-11", s.group), nil).Decode(&m)
		out := map[int64][3]*int64{}
		for _, b := range m.Bills {
			out[b.ID] = [3]*int64{b.BillID, b.TransactionID, b.AccountID}
		}
		return out
	}
	due := s.readBill(t, s.jordan, bill.ID).Dues[0].Entry.EntryID
	mine, theirs := rows(s.jordan), rows(s.casey)
	if r := mine[entry.EntryID]; r[0] != nil || r[1] == nil || *r[1] != s.tx || r[2] == nil || *r[2] != s.everyday {
		t.Errorf("Jordan's transaction row = %v", r)
	}
	if r := theirs[entry.EntryID]; r[0] != nil || r[1] != nil || r[2] != nil {
		t.Errorf("Casey's transaction row = %v", r)
	}
	for _, r := range [][3]*int64{mine[due], theirs[due]} {
		if r[0] == nil || *r[0] != bill.ID || r[1] != nil || r[2] != nil {
			t.Errorf("bill row = %v", r)
		}
	}
	wantStatus(t, s.e.As(s.jordan).Do("DELETE", path, nil), 204)
	if p := wantProblem(t, s.e.As(s.jordan).Do("DELETE", path, nil), 409); p.Detail != "This transaction is not split." {
		t.Fatalf("again = %+v", p)
	}
	for field, over := range map[string]any{"billTypeId": 999, "payerId": int64(s.riley)} {
		body := maps.Clone(in)
		body[field] = over
		if p := wantProblem(t, s.e.As(s.jordan).Do("PUT", path, body), 422); p.Field != field {
			t.Errorf("%s = %+v", field, p)
		}
	}
}

func TestLinkToBillDue(t *testing.T) {
	s := newLinkSetup(t)
	b := s.addBill(t, s.jordan, map[string]any{"firstOn": "2026-11-10"})
	path := at("/transactions/%d/links", s.tx)
	link := map[string]any{"kind": "bill", "billId": b.ID, "scheduledOn": "2026-11-10"}
	wantStatus(t, s.e.As(s.jordan).Do("POST", path, map[string]any{"kind": "bill", "billId": b.ID, "scheduledOn": "2026-11-11"}), 404)
	if p := wantProblem(t, s.e.As(s.jordan).Do("POST", path, map[string]any{"kind": "bill", "scheduledOn": "2026-11-10"}), 422); p.Field != "billId" {
		t.Fatalf("no bill = %+v", p)
	}
	if p := wantProblem(t, s.e.As(s.jordan).Do("POST", path, map[string]any{"kind": "bill", "billId": b.ID}), 422); p.Field != "scheduledOn" {
		t.Fatalf("no due date = %+v", p)
	}
	wantStatus(t, s.e.As(s.jordan).Do("POST", path, link), 204)
	if d := s.readBill(t, s.jordan, b.ID).Dues[0]; *d.Actual != 12000 || d.Status != "paid" {
		t.Fatalf("due = %+v", d)
	}
}

// TestLinkToBillInOneCurrency: a transaction links to a bill only in its
// currency, by the bill or by the group's entry.
func TestLinkToBillInOneCurrency(t *testing.T) {
	s := newLinkSetup(t)
	own := s.addBill(t, s.jordan, map[string]any{"firstOn": "2026-11-10"})
	scalar(t, s.e, `update accounts set currency = 'EUR' where id = $1 returning 0`, s.everyday)
	for _, link := range []map[string]any{
		{"kind": "bill", "billId": own.ID, "scheduledOn": "2026-11-10"},
		{"kind": "bill", "billId": s.bill.ID, "scheduledOn": "2026-11-10"},
	} {
		p := wantProblem(t, s.e.As(s.jordan).Do("POST", at("/transactions/%d/links", s.tx), link), 409)
		if p.Detail != "The transaction and the bill must be in the same currency." {
			t.Errorf("link %v = %+v", link, p)
		}
	}
}

// billCalls are the calls on one bill, each with a body that is valid.
func (s linkSetup) billCalls(b oneBillBody, loan int64) []struct {
	method, path string
	body         any
} {
	one := at("/bills/%d", b.ID)
	return []struct {
		method, path string
		body         any
	}{
		{"PUT", one, phoneBill(map[string]any{"revision": b.Revision, "paidFromAccountId": s.everyday, "expectedCents": 6600})},
		{"DELETE", one, nil},
		{"POST", one + "/stop", nil},
		{"PATCH", one + "/dues/2026-11-20", map[string]any{"comment": "Cold month"}},
		{"PUT", one + "/split", s.splitBody("2026-12-01")},
		{"POST", one + "/account", map[string]any{"accountId": loan}},
		{"GET", one, nil},
		{"GET", one + "/history", nil},
		{"DELETE", one + "/split", nil},
		{"PUT", one + "/split/paid-from", map[string]any{"paidFromAccountId": nil}},
	}
}

func TestBillRightsEndpoint(t *testing.T) {
	s := newLinkSetup(t)
	b := s.addBill(t, s.jordan, map[string]any{"paidFromAccountId": s.everyday})
	calls := s.billCalls(b, s.everyday)
	for _, c := range calls {
		if p := wantProblem(t, s.e.As(s.riley).Do(c.method, c.path, c.body), 404); p.Detail != "Not found, or not shared with you." {
			t.Errorf("a stranger: %s %s = %+v", c.method, c.path, p)
		}
	}
	s.shareAccount(t, s.everyday, s.casey, "view")
	for _, c := range calls[:6] {
		if p := wantProblem(t, s.e.As(s.casey).Do(c.method, c.path, c.body), 403); p.Detail != "Your rights on this bill do not allow this." {
			t.Errorf("a viewer: %s %s = %+v", c.method, c.path, p)
		}
	}
	for _, c := range calls[6:8] {
		wantStatus(t, s.e.As(s.casey).Do(c.method, c.path, c.body), 200)
	}
	s.shareAccount(t, s.everyday, s.casey, "none")
	split := s.splitBill(t, nil)
	if p := wantProblem(t, s.e.As(s.casey).Do("PUT", at("/bills/%d/split/paid-from", split.ID), map[string]any{"paidFromAccountId": nil}), 403); p.Detail != "Your rights on this bill do not allow this." {
		t.Errorf("a member who does not pay = %+v", p)
	}
	var list []oneBillBody
	s.e.As(s.casey).Do("GET", at("/bills"), nil).Decode(&list)
	if !slices.ContainsFunc(list, func(x oneBillBody) bool { return x.ID == split.ID }) || slices.ContainsFunc(list, func(x oneBillBody) bool { return x.ID == b.ID }) {
		t.Errorf("Casey lists %+v", list)
	}
	txCalls := []struct {
		method, path string
		body         any
	}{
		{"POST", at("/transactions/%d/bill", s.tx), phoneBill(map[string]any{"firstOn": "2026-11-10"})},
		{"PUT", at("/transactions/%d/split", s.tx), map[string]any{"groupId": s.group, "billTypeId": s.billType}},
		{"DELETE", at("/transactions/%d/split", s.tx), nil},
	}
	for _, c := range txCalls {
		wantProblem(t, s.e.As(s.casey).Do(c.method, c.path, c.body), 404)
	}
	s.shareAccount(t, s.everyday, s.casey, "view")
	for _, c := range txCalls {
		wantProblem(t, s.e.As(s.casey).Do(c.method, c.path, c.body), 403)
	}
}

func TestBillInputFields(t *testing.T) {
	s := newLinkSetup(t)
	b := s.addBill(t, s.jordan, nil)
	split := s.splitBill(t, nil)
	one, two := at("/bills/%d", b.ID), at("/bills/%d", split.ID)
	with := func(over map[string]any) map[string]any {
		in := s.splitBody("2026-12-01")
		maps.Copy(in, over)
		return in
	}
	half := []map[string]any{{"personId": s.jordan, "bp": 5000}}
	for name, c := range map[string]struct {
		method, path string
		body         any
		field        string
	}{
		"no name":                  {"POST", at("/bills"), phoneBill(map[string]any{"name": " "}), "name"},
		"no amount":                {"POST", at("/bills"), phoneBill(map[string]any{"expectedCents": 0}), "expectedCents"},
		"a mistyped year":          {"POST", at("/bills"), phoneBill(map[string]any{"firstOn": "2062-11-20"}), "firstOn"},
		"an unknown repeat":        {"POST", at("/bills"), phoneBill(map[string]any{"repeat": "weekly"}), "repeat"},
		"paid nothing":             {"POST", at("/bills"), phoneBill(map[string]any{"actualCents": 0}), "actualCents"},
		"an account not seen":      {"POST", at("/bills"), phoneBill(map[string]any{"paidFromAccountId": 999}), "paidFromAccountId"},
		"a new bill's bill type":   {"POST", at("/bills"), phoneBill(map[string]any{"split": with(map[string]any{"billTypeId": 999})}), "billTypeId"},
		"no revision":              {"PUT", one, phoneBill(nil), "revision"},
		"a change with a split":    {"PUT", one, phoneBill(map[string]any{"revision": b.Revision, "split": s.splitBody("")}), "split"},
		"a change with a payment":  {"PUT", one, phoneBill(map[string]any{"revision": b.Revision, "actualCents": 5}), "actualCents"},
		"a due date too far":       {"PATCH", one + "/dues/2026-11-20", map[string]any{"dueOn": "2062-11-20"}, "dueOn"},
		"a due date's amount":      {"PATCH", one + "/dues/2026-11-20", map[string]any{"expectedCents": -1}, "expectedCents"},
		"paid and cleared":         {"PATCH", one + "/dues/2026-11-20", map[string]any{"actualCents": 5, "clearActual": true}, "actualCents"},
		"a long comment":           {"PATCH", one + "/dues/2026-11-20", map[string]any{"comment": strings.Repeat("x", 501)}, "comment"},
		"a due date's percentages": {"PATCH", two + "/dues/2026-11-20", map[string]any{"portions": half}, "portions"},
		"no start":                 {"PUT", one + "/split", s.splitBody(""), "fromOn"},
		"a payer not in it":        {"PUT", one + "/split", with(map[string]any{"payerId": s.riley}), "payerId"},
		"a split's percentages":    {"PUT", one + "/split", with(map[string]any{"portions": half}), "portions"},
		"a card as paid from":      {"PUT", two + "/split/paid-from", map[string]any{"paidFromAccountId": s.visa}, "paidFromAccountId"},
		"no loan to move to":       {"POST", one + "/account", map[string]any{"accountId": s.everyday}, "accountId"},
		"no account to move to":    {"POST", one + "/account", map[string]any{}, "accountId"},
		"a new bill with no group": {"POST", at("/bills"), phoneBill(map[string]any{"split": with(map[string]any{"groupId": nil})}), "groupId"},
		"a split with no group":    {"PUT", one + "/split", with(map[string]any{"groupId": nil}), "groupId"},
		"a transaction, no group":  {"PUT", at("/transactions/%d/split", s.tx), map[string]any{"billTypeId": s.billType}, "groupId"},
		"a due date never seen":    {"PATCH", one + "/dues/9999-11-20", map[string]any{"comment": "x"}, "scheduledOn"},
		"a link to one never seen": {"POST", at("/transactions/%d/links", s.tx), map[string]any{"kind": "bill", "billId": b.ID, "scheduledOn": "9999-11-20"}, "scheduledOn"},
	} {
		t.Run(name, func(t *testing.T) {
			if p := wantProblem(t, s.e.As(s.jordan).Do(c.method, c.path, c.body), 422); p.Field != c.field || p.Detail == "" {
				t.Errorf("answer = %+v, want field %s", p, c.field)
			}
		})
	}
	wantProblem(t, s.e.As(s.jordan).Do("PATCH", one+"/dues/today", map[string]any{}), 400)
}

// TestBillDueUnchanged: a change of nothing stores nothing.
func TestBillDueUnchanged(t *testing.T) {
	s := newLinkSetup(t)
	b := s.splitBill(t, nil)
	stored := func() int64 { return scalar(t, s.e, `select count(*) from bill_dues where bill_id = $1`, b.ID) }
	was := stored()
	for _, body := range []map[string]any{{}, {"comment": ""}, {"dueOn": "2027-02-20", "expectedCents": 6500}} {
		res := s.e.As(s.jordan).Do("PATCH", at("/bills/%d/dues/2027-02-20", b.ID), body)
		wantStatus(t, res, 200)
		var d billDueBody
		res.Decode(&d)
		if d.DueOn != "2027-02-20" || *d.Expected != 6500 || d.Entry != nil {
			t.Errorf("%v = %s", body, res.Body)
		}
		if n := stored(); n != was {
			t.Errorf("%v stored %d due dates, want %d", body, n, was)
		}
	}
	wantProblem(t, s.e.As(s.jordan).Do("PATCH", at("/bills/%d/dues/9999-11-20", b.ID), map[string]any{}), 422)
	if n := stored(); n != was {
		t.Errorf("a far day stored %d due dates, want %d", n, was)
	}
}

// billOf returns the bill of an account's payment.
func (s linkSetup) billOf(t *testing.T, account int64) int64 {
	t.Helper()
	return scalar(t, s.e, `select id from bills where account_id = $1`, account)
}

// pay links a new charge on Everyday to an account as a payment.
func (s linkSetup) pay(t *testing.T, account int64, on string, cents int64) int64 {
	t.Helper()
	tx := syncedTx(t, s.e, s.everyday, on, -cents, "HOME LENDER")
	wantStatus(t, s.e.As(s.jordan).Do("POST", at("/transactions/%d/links", tx), map[string]any{"kind": "payment", "targetAccountId": account}), 204)
	return tx
}

// TestAccountBillPayments: the bill of a loan lists the payments that count toward
// each due date, with the part that counts there, and says which one the reader can
// mark Paid another way.
func TestAccountBillPayments(t *testing.T) {
	s := newLinkSetup(t)
	loan := createManual(t, s.e, s.jordan, "Mortgage", "loan", -25000000, "2026-11-01").ID
	scalar(t, s.e, `update accounts set created_at = '2026-08-20T00:00:00Z' where id = $1 returning 0`, loan)
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/accounts/%d/details", loan), map[string]any{"dueDay": 10, "rateBp": 600, "paymentCents": 10000, "termMonths": 360}), 204)
	id := s.billOf(t, loan)
	tx := s.pay(t, loan, "2026-10-09", 15000)
	paid := func(b oneBillBody) string {
		var out []string
		for _, d := range b.Dues {
			text := d.DueOn + " " + d.Status + " " + fmt.Sprint(d.Left)
			for _, p := range d.Transactions {
				text += fmt.Sprintf(" paid %d on %s", p.Amount, p.PostedOn)
				if p.Description != nil {
					text += " " + *p.Description + " from " + *p.AccountName
				}
				if p.TransactionID != nil {
					text += fmt.Sprintf(" tx%d", *p.TransactionID-tx)
				}
			}
			if d.Can["handled"] {
				text += " can"
			}
			out = append(out, text)
		}
		return strings.Join(out, "\n")
	}
	want := func(who money.PersonID, lines ...string) {
		t.Helper()
		if got := paid(s.readBill(t, who, id)); got != strings.Join(lines, "\n") {
			t.Fatalf("reads\n%s\nwant\n%s", got, strings.Join(lines, "\n"))
		}
	}
	// The paid date can be marked too: its payment would then pay all of October.
	const from = " HOME LENDER from Everyday"
	want(s.jordan, "2026-09-10 paid 0 paid 10000 on 2026-10-09"+from+" tx0 can",
		"2026-10-10 overdue 5000 paid 5000 on 2026-10-09"+from+" tx0 can", "2026-11-10 overdue 10000 can", "2026-12-10 notPaid 10000")
	s.shareAccount(t, loan, s.riley, "view")
	want(s.riley, "2026-09-10 paid 0 paid 10000 on 2026-10-09", "2026-10-10 overdue 5000 paid 5000 on 2026-10-09", "2026-11-10 overdue 10000", "2026-12-10 notPaid 10000")
	s.shareAccount(t, s.everyday, s.riley, "view")
	want(s.riley, "2026-09-10 paid 0 paid 10000 on 2026-10-09"+from, "2026-10-10 overdue 5000 paid 5000 on 2026-10-09"+from,
		"2026-11-10 overdue 10000", "2026-12-10 notPaid 10000")

	// The flag's operation is markDueHandled, or unmarkDueHandled once it is marked.
	wantStatus(t, s.e.As(s.jordan).Do("POST", at("/accounts/%d/handled/2026-11-10", loan), map[string]any{}), 204)
	want(s.jordan, "2026-09-10 paid 0 paid 10000 on 2026-10-09"+from+" tx0 can",
		"2026-10-10 overdue 5000 paid 5000 on 2026-10-09"+from+" tx0 can", "2026-11-10 handled 0 can", "2026-12-10 notPaid 10000")
	wantStatus(t, s.e.As(s.jordan).Do("DELETE", at("/accounts/%d/handled/2026-11-10", loan), nil), 204)
	want(s.jordan, "2026-09-10 paid 0 paid 10000 on 2026-10-09"+from+" tx0 can",
		"2026-10-10 overdue 5000 paid 5000 on 2026-10-09"+from+" tx0 can", "2026-11-10 overdue 10000 can", "2026-12-10 notPaid 10000")
}

// TestDueInASettledMonth: an amount due marked Paid another way says once its group has
// settled its month, and taking the mark back answers 409 then.
func TestDueInASettledMonth(t *testing.T) {
	s := newLinkSetup(t)
	loan := createManual(t, s.e, s.jordan, "Mortgage", "loan", -25000000, "2026-11-01").ID
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/accounts/%d/details", loan), map[string]any{"dueDay": 10, "rateBp": 600, "paymentCents": 10000, "termMonths": 360}), 204)
	scalar(t, s.e, `update accounts set created_at = '2026-08-20T00:00:00Z' where id = $1 returning 0`, loan)
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/bills/%d/split", s.billOf(t, loan)), s.splitBody("2026-11-10")), 200)
	handled := at("/accounts/%d/handled/2026-11-10", loan)
	wantStatus(t, s.e.As(s.jordan).Do("POST", handled, map[string]any{}), 204)
	due := func() dueBody {
		t.Helper()
		var all []dueBody
		s.e.As(s.jordan).Do("GET", at("/accounts/%d/due", loan), nil).Decode(&all)
		for _, d := range all {
			if d.DueOn == "2026-11-10" {
				return d
			}
		}
		t.Fatalf("no 2026-11-10 in %+v", all)
		return dueBody{}
	}
	if d := due(); !d.Handled || d.Settled != nil {
		t.Fatalf("before = %+v", d)
	}
	s.settleMonth(t, "2026-11")
	if d := due(); !d.Handled || d.Settled == nil || !*d.Settled {
		t.Fatalf("settled = %+v", d)
	}
	wantProblem(t, s.e.As(s.jordan).Do("DELETE", handled, nil), 409)
}

// TestAccountBillPayoff: a promotion's payoff is marked, in a split too.
func TestAccountBillPayoff(t *testing.T) {
	s := newLinkSetup(t)
	setDays(t, s.e, s.jordan, 15)
	promo := createManual(t, s.e, s.jordan, "Sofa", "promotion", -90000, "2026-11-01").ID
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/accounts/%d/details", promo), map[string]any{"dueDay": 25, "paymentCents": 10000,
		"promoEndOn": "2026-11-23", "payoffDays": 3, "postPromoRateBp": 2499}), 204)
	id := s.billOf(t, promo)
	payoff := func(who money.PersonID) bool {
		t.Helper()
		d := s.readBill(t, who, id).Dues[0]
		if d.DueOn != "2026-11-20" {
			t.Fatalf("due = %+v", d)
		}
		return d.Payoff != nil && *d.Payoff
	}
	if !payoff(s.jordan) {
		t.Error("the payoff is not marked")
	}
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/bills/%d/split", id), s.splitBody("2026-11-20")), 200)
	for _, who := range []money.PersonID{s.jordan, s.casey} {
		if !payoff(who) {
			t.Errorf("%d reads no payoff in the split", who)
		}
	}
}

// TestBillCurrencyAndFinished: a bill says which currency its amounts are in, and
// whether nothing is left to pay of it for good.
func TestBillCurrencyAndFinished(t *testing.T) {
	s := newLinkSetup(t)
	loan := carLoan(t, s.e, s.jordan)
	scalar(t, s.e, `update accounts set currency = 'EUR' where id = $1 returning 0`, loan)
	due := s.addBill(t, s.jordan, map[string]any{"name": "Due"})
	late := s.addBill(t, s.jordan, map[string]any{"name": "Late, stopped", "firstOn": "2026-10-20"})
	stopped := s.addBill(t, s.jordan, map[string]any{"name": "Stopped"})
	for _, b := range []oneBillBody{late, stopped} {
		wantStatus(t, s.e.As(s.jordan).Do("POST", at("/bills/%d/stop", b.ID), nil), 204)
	}
	once := s.addBill(t, s.jordan, map[string]any{"name": "Once, paid", "repeat": "never", "firstOn": "2026-11-10", "actualCents": 6500})
	open := s.addBill(t, s.jordan, map[string]any{"name": "Once", "repeat": "never"})
	var list []oneBillBody
	s.e.As(s.jordan).Do("GET", at("/bills"), nil).Decode(&list)
	got := map[int64]string{}
	for _, b := range list {
		got[b.ID] = fmt.Sprint(b.Currency, " ", b.Finished)
	}
	delete(got, s.bill.ID)
	want := map[int64]string{s.billOf(t, loan): "EUR false", due.ID: "USD false", late.ID: "USD false", stopped.ID: "USD true", once.ID: "USD true", open.ID: "USD false"}
	if !maps.Equal(got, want) {
		t.Fatalf("list = %v, want %v", got, want)
	}
}

// TestListPaidBills: what was paid in a month, with its two totals.
func TestListPaidBills(t *testing.T) {
	s := newLinkSetup(t)
	id := s.addBill(t, s.jordan, map[string]any{"name": "Phone", "repeat": "never", "firstOn": "2026-11-10", "actualCents": 6500}).ID
	var month struct {
		Month, FirstMonth, LastMonth string
		BillsPaid                    struct {
			TotalCents      int64
			OtherCurrencies []any
		}
		CardPayments *struct{}
		Bills        []map[string]any
	}
	r := s.e.As(s.jordan).Do("GET", at("/bills/paid?month=2026-11"), nil)
	wantStatus(t, r, 200)
	r.Decode(&month)
	if month.Month != "2026-11" || month.FirstMonth != "2026-11" || month.LastMonth < month.Month || month.CardPayments != nil ||
		month.BillsPaid.TotalCents != 16500 || month.BillsPaid.OtherCurrencies == nil || len(month.Bills) != 2 { // with the bill of the setup
		t.Fatalf("month = %+v", month)
	}
	want := map[string]any{"billId": float64(id), "kind": "bill", "name": "Phone", "nameHidden": false, "scheduledOn": "2026-11-10",
		"dueOn": "2026-11-10", "status": "paid", "currency": "USD", "paidCents": float64(6500)}
	if !maps.Equal(month.Bills[0], want) {
		t.Errorf("row = %v, want %v", month.Bills[0], want)
	}
	wantStatus(t, s.e.As(s.jordan).Do("GET", at("/bills/paid"), nil), 200)
	for _, bad := range []string{"2020-01", "November"} {
		wantStatus(t, s.e.As(s.jordan).Do("GET", at("/bills/paid?month=%s", bad), nil), 422)
	}
}

// TestSplitNeedsDollars: nothing in another currency can be split. A new bill is
// refused on the account it is paid from.
func TestSplitNeedsDollars(t *testing.T) {
	s := newLinkSetup(t)
	bill := s.addBill(t, s.jordan, map[string]any{"paidFromAccountId": s.everyday})
	dollars := s.splitBill(t, map[string]any{"paidFromAccountId": nil})
	scalar(t, s.e, `update accounts set currency = 'EUR' where id = $1 returning 0`, s.everyday)
	split := map[string]any{"groupId": s.group, "billTypeId": s.billType, "payerId": s.casey}
	for _, c := range []struct {
		method, path string
		body         any
		status       int
		field, want  string
	}{
		{"PUT", at("/bills/%d/split", bill.ID), s.splitBody("2026-12-20"), 409, "", "Only a bill in US dollars can be split."},
		{"POST", at("/bills"), phoneBill(map[string]any{"paidFromAccountId": s.everyday, "split": split}), 422, "paidFromAccountId",
			"Only a bill in US dollars can be split. Choose an account in US dollars."},
		{"PUT", at("/bills/%d", dollars.ID), phoneBill(map[string]any{"revision": dollars.Revision, "paidFromAccountId": s.everyday}), 422, "paidFromAccountId",
			"Choose a visible checking or savings account in US dollars that you can edit."},
		{"PUT", at("/transactions/%d/split", s.tx), map[string]any{"groupId": s.group, "billTypeId": s.billType}, 409, "", "Only a payment in US dollars can be split."},
		{"POST", at("/transactions/%d/bill", s.tx), phoneBill(map[string]any{"firstOn": "2026-11-10", "split": split}), 409, "", "Only a payment in US dollars can be split."},
	} {
		if p := wantProblem(t, s.e.As(s.jordan).Do(c.method, c.path, c.body), c.status); p.Field != c.field || p.Detail != c.want {
			t.Errorf("%s %s = %+v", c.method, c.path, p)
		}
	}
	if b := s.readBill(t, s.jordan, bill.ID); b.Currency != "EUR" || !slices.Equal(b.DueCurrencies, []string{"EUR"}) || b.Can["split"] {
		t.Errorf("a bill in %s with due dates in %v, can split %v", b.Currency, b.DueCurrencies, b.Can["split"])
	}
}

// TestBillMoveTo: a bill names the loans it can go on as.
func TestBillMoveTo(t *testing.T) {
	s := newLinkSetup(t)
	loan := carLoan(t, s.e, s.jordan)
	b := s.addBill(t, s.jordan, nil)
	if got := s.readBill(t, s.jordan, b.ID).MoveTo; len(got) != 1 || got[0].ID != loan || got[0].Name == "" {
		t.Errorf("a bill can go on as %+v", got)
	}
	res := s.e.As(s.jordan).Do("GET", at("/bills/%d", s.billOf(t, loan)), nil)
	if !strings.Contains(string(res.Body), `"moveTo":[]`) {
		t.Errorf("the loan's own bill = %s", res.Body)
	}
}

// TestBillConflicts: each reason a bill, its split or its payment stays as it is.
func TestBillConflicts(t *testing.T) {
	type call struct {
		method, path string
		body         any
	}
	paid := map[string]any{"firstOn": "2026-11-10", "actualCents": 6500}
	for name, c := range map[string]struct {
		make func(t *testing.T, s linkSetup) call
		want string
	}{
		"changed since": {func(t *testing.T, s linkSetup) call {
			b := s.addBill(t, s.jordan, nil)
			wantStatus(t, s.e.As(s.jordan).Do("PATCH", at("/bills/%d/dues/2026-11-20", b.ID), map[string]any{"comment": "x"}), 200)
			wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/bills/%d", b.ID), phoneBill(map[string]any{"name": "Mobile", "revision": s.readBill(t, s.jordan, b.ID).Revision})), 200)
			return call{"PUT", at("/bills/%d", b.ID), phoneBill(map[string]any{"revision": b.Revision})}
		}, "This bill changed. Check it and save again."},
		"stopped": {func(t *testing.T, s linkSetup) call {
			b := s.addBill(t, s.jordan, nil)
			wantStatus(t, s.e.As(s.jordan).Do("POST", at("/bills/%d/stop", b.ID), nil), 204)
			return call{"PUT", at("/bills/%d", b.ID), phoneBill(map[string]any{"name": "Mobile", "revision": s.readBill(t, s.jordan, b.ID).Revision})}
		}, "This bill is stopped, so it cannot change."},
		"paid once": {func(t *testing.T, s linkSetup) call {
			in := map[string]any{"repeat": "never"}
			maps.Copy(in, paid)
			b := s.addBill(t, s.jordan, in)
			return call{"PUT", at("/bills/%d", b.ID), phoneBill(map[string]any{"repeat": "never", "firstOn": "2026-11-20", "revision": b.Revision})}
		}, "This bill is already paid. Change the date on its due date instead."},
		"two on one day": {func(t *testing.T, s linkSetup) call {
			b := s.addBill(t, s.jordan, map[string]any{"firstOn": "2026-11-10"})
			once := phoneBill(map[string]any{"firstOn": "2026-12-10", "repeat": "never", "revision": b.Revision})
			wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/bills/%d", b.ID), once), 200)
			return call{"PATCH", at("/bills/%d/dues/2026-12-10", b.ID), map[string]any{"dueOn": "2026-11-10"}}
		}, "This bill has another due date on that day. Choose another day."},
		"delete a paid bill": {func(t *testing.T, s linkSetup) call {
			return call{"DELETE", at("/bills/%d", s.addBill(t, s.jordan, paid).ID), nil}
		}, "This bill has a payment, so it cannot be deleted. Stop it instead."},
		"delete a split bill": {func(t *testing.T, s linkSetup) call {
			return call{"DELETE", at("/bills/%d", s.splitBill(t, nil).ID), nil}
		}, "This bill has a month shared with a group, so it cannot be deleted. Stop it instead."},
		"linked and handled": {func(t *testing.T, s linkSetup) call {
			b := s.addBill(t, s.jordan, map[string]any{"firstOn": "2026-11-10"})
			wantStatus(t, s.e.As(s.jordan).Do("POST", at("/transactions/%d/links", s.tx), map[string]any{"kind": "bill", "billId": b.ID, "scheduledOn": "2026-11-10"}), 204)
			return call{"PATCH", at("/bills/%d/dues/2026-11-10", b.ID), map[string]any{"handled": true}}
		}, "A linked transaction already pays this due date."},
		"a linked amount": {func(t *testing.T, s linkSetup) call {
			b := s.addBill(t, s.jordan, map[string]any{"firstOn": "2026-11-10"})
			wantStatus(t, s.e.As(s.jordan).Do("POST", at("/transactions/%d/links", s.tx), map[string]any{"kind": "bill", "billId": b.ID, "scheduledOn": "2026-11-10"}), 204)
			return call{"PATCH", at("/bills/%d/dues/2026-11-10", b.ID), map[string]any{"actualCents": 5}}
		}, "This bill's amount comes from its linked transactions."},
		"a settled month": {func(t *testing.T, s linkSetup) call {
			b := s.splitBill(t, map[string]any{"firstOn": "2026-10-10", "actualCents": 6500})
			s.settleMonth(t, "2026-10")
			return call{"PATCH", at("/bills/%d/dues/2026-10-10", b.ID), map[string]any{"comment": "late"}}
		}, "This bill's month is settled. Reopen the month to change it."},
		"percentages without a split": {func(t *testing.T, s linkSetup) call {
			b := s.addBill(t, s.jordan, nil)
			return call{"PATCH", at("/bills/%d/dues/2026-11-20", b.ID), map[string]any{"portions": []map[string]any{{"personId": s.jordan, "bp": 10000}}}}
		}, "This due date is not split yet, so its split cannot change."},
		"a loan's bill": {func(t *testing.T, s linkSetup) call {
			setDays(t, s.e, s.jordan, 1, 15)
			id := scalar(t, s.e, `select id from bills where account_id = $1`, carLoan(t, s.e, s.jordan))
			return call{"POST", at("/bills/%d/stop", id), nil}
		}, "This bill follows its account. Change the account instead."},
		"a card's split": {func(t *testing.T, s linkSetup) call {
			setDays(t, s.e, s.jordan, 1, 15)
			wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/accounts/%d/details", s.visa), map[string]any{"dueDay": 20, "rateBp": 2499, "minPaymentCents": 3500}), 204)
			id := scalar(t, s.e, `select id from bills where account_id = $1`, s.visa)
			return call{"PUT", at("/bills/%d/split", id), s.splitBody("2026-12-01")}
		}, "A card payment cannot be split. Split the purchase instead."},
		"a loan's payment linked as a bill": {func(t *testing.T, s linkSetup) call {
			setDays(t, s.e, s.jordan, 1, 15)
			id := scalar(t, s.e, `select id from bills where account_id = $1`, carLoan(t, s.e, s.jordan))
			return call{"POST", at("/transactions/%d/links", s.tx), map[string]any{"kind": "bill", "billId": id, "scheduledOn": "2026-12-10"}}
		}, "Link this as a payment to the account instead."},
		"a loan already split": {func(t *testing.T, s linkSetup) call {
			setDays(t, s.e, s.jordan, 1, 15)
			loan := carLoan(t, s.e, s.jordan)
			id := scalar(t, s.e, `select id from bills where account_id = $1`, loan)
			wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/bills/%d/split", id), s.splitBody("2026-12-10")), 200)
			return call{"POST", at("/bills/%d/account", s.splitBill(t, nil).ID), map[string]any{"accountId": loan}}
		}, "This account's payment is already split. End that split first."},
		"split a bill's payment": {func(t *testing.T, s linkSetup) call {
			wantStatus(t, s.e.As(s.jordan).Do("POST", at("/transactions/%d/bill", s.tx), phoneBill(map[string]any{"firstOn": "2026-11-10"})), 201)
			return call{"PUT", at("/transactions/%d/split", s.tx), map[string]any{"groupId": s.group, "billTypeId": s.billType}}
		}, "This transaction pays a bill. Split the bill instead."},
		"split a card payment": {func(t *testing.T, s linkSetup) call {
			wantStatus(t, s.e.As(s.jordan).Do("POST", at("/transactions/%d/links", s.tx), map[string]any{"kind": "payment", "targetAccountId": s.visa}), 204)
			return call{"PUT", at("/transactions/%d/split", s.tx), map[string]any{"groupId": s.group, "billTypeId": s.billType}}
		}, "This transaction is already linked."},
	} {
		t.Run(name, func(t *testing.T) {
			s := newLinkSetup(t)
			x := c.make(t, s)
			if p := wantProblem(t, s.e.As(s.jordan).Do(x.method, x.path, x.body), http.StatusConflict); p.Detail != c.want {
				t.Fatalf("detail = %q, want %q", p.Detail, c.want)
			}
		})
	}
}

// TestBillScopes: a token reads bills with read:accounts and changes them with
// write:accounts.
func TestBillScopes(t *testing.T) {
	e := apitest.New(t)
	jordan := e.Person("Jordan")
	wantStatus(t, e.AsToken(jordan, "write:accounts").Do("POST", at("/bills"), phoneBill(nil)), 201)
	wantStatus(t, e.AsToken(jordan, "read:accounts").Do("POST", at("/bills"), phoneBill(nil)), 403)
	wantStatus(t, e.AsToken(jordan, "read:accounts").Do("GET", at("/bills"), nil), 200)
	wantStatus(t, e.AsToken(jordan, "read:splits").Do("GET", at("/bills"), nil), 403)
	wantStatus(t, e.AsAdmin().Do("GET", at("/bills"), nil), 403)
}

// TestMonthReadBeforeSaving: a month whose rows cannot be read is not settled or
// reopened, so an error always means that nothing changed.
func TestMonthReadBeforeSaving(t *testing.T) {
	s := newLinkSetup(t)
	wantStatus(t, s.e.As(s.jordan).Do("PUT", at("/transactions/%d/split", s.tx), map[string]any{"groupId": s.group, "billTypeId": s.billType}), 200)
	path := at("/groups/%d/months/2026-11", s.group)
	exec := func(sql string) {
		t.Helper()
		if _, err := s.e.DB.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		does    string
		settled int64 // months, after it works
	}{{"settle", 1}, {"reopen", 0}} {
		var m monthBody
		s.e.As(s.jordan).Do("GET", path, nil).Decode(&m)
		call := func() *apitest.Response {
			return s.e.As(s.jordan).Do("POST", path+"/"+c.does, map[string]any{"version": m.Version})
		}
		settled := func() int64 {
			return scalar(t, s.e, `select count(*) from settled_months where group_id = $1`, s.group)
		}
		was := settled()
		exec(`alter table account_shares rename to away`)
		wantStatus(t, call(), 500)
		exec(`alter table away rename to account_shares`)
		if n := settled(); n != was {
			t.Fatalf("a failed %s leaves %d settled months, want %d", c.does, n, was)
		}
		wantStatus(t, call(), 200)
		if n := settled(); n != c.settled {
			t.Fatalf("%s leaves %d settled months, want %d", c.does, n, c.settled)
		}
	}
}
