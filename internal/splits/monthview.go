package splits

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
)

// Reasons a month cannot be settled, in the order they are checked.
const (
	blockerSettled = "already settled"
	blockerEarlier = "an earlier month is not settled"
	blockerNoBills = "no bills"
)

// MonthView is one month of a group: its bills, each person's balance, and
// who pays whom. Settled is nil for a month that is not settled. For a
// settled month Transfers are the ones recorded when it was settled.
// Balances count only bills with an actual amount. Version changes when any
// bill of the month changes or the month is settled or reopened.
// SettleBlocker is "" when CanSettle is true. CanReopen is true only for the
// latest settled month. MoveTo is where its bills without an actual amount go when
// it is settled, nil for a settled month. People names every person the view refers to: the
// current members and anyone in the balances, transfers, bills, or
// settlement, including people who have left the group. It is ordered by ID.
type MonthView struct {
	Month         months.Month
	Settled       *Settlement
	Bills         []Entry
	Balances      []money.Balance
	Transfers     []money.Transfer
	Version       string
	CanSettle     bool
	SettleBlocker string
	CanReopen     bool
	MoveTo        *months.Month
	People        []Member
}

// Settlement records who settled a month, when, and the transfers then.
type Settlement struct {
	At        time.Time
	By        Member
	Transfers []money.Transfer
}

// MonthSummary is one line of the month list. BillCount counts bills that
// are not deleted. OverdueCount counts those that are overdue.
type MonthSummary struct {
	Month        months.Month
	Settled      bool
	BillCount    int
	OverdueCount int
	// Settlement and People are set for a settled month only: who settled
	// it, when, the recorded transfers, and the people those name, including
	// anyone who has left the group.
	Settlement *SettledSummary
	People     []Member
}

// SettledSummary is a month settlement as the month list gives it.
type SettledSummary struct {
	At        time.Time
	By        money.PersonID
	Transfers []money.Transfer
}

// transferRecord is a transfer as settled_months.transfers stores it. The
// column holds a JSON array of these.
type transferRecord struct {
	FromPersonID int64 `json:"fromPersonId"`
	ToPersonID   int64 `json:"toPersonId"`
	Cents        int64 `json:"cents"`
}

// transferRecords returns t as stored records. It never returns nil.
func transferRecords(t []money.Transfer) []transferRecord {
	recs := make([]transferRecord, 0, len(t))
	for _, x := range t {
		recs = append(recs, transferRecord{FromPersonID: int64(x.From), ToPersonID: int64(x.To), Cents: int64(x.Amount)})
	}
	return recs
}

// encodeTransfers returns the JSON that settled_months.transfers stores.
// No transfers give "[]".
func encodeTransfers(t []money.Transfer) ([]byte, error) {
	b, err := json.Marshal(transferRecords(t))
	if err != nil {
		return nil, fmt.Errorf("encode transfers: %w", err)
	}
	return b, nil
}

// decodeTransfers reads what encodeTransfers wrote. It never returns nil.
func decodeTransfers(b []byte) ([]money.Transfer, error) {
	var recs []transferRecord
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("decode transfers: %w", err)
	}
	out := make([]money.Transfer, 0, len(recs))
	for _, r := range recs {
		out = append(out, money.Transfer{From: money.PersonID(r.FromPersonID), To: money.PersonID(r.ToPersonID), Amount: money.Cents(r.Cents)})
	}
	return out, nil
}

// monthVersion returns the version of a month: the hex SHA-256 of
// "<YYYY-MM>|settled=<true|false>|<id>:<revision>,<id>:<revision>,..."
// with one id:revision for each bill that is not deleted, in ascending ID
// order. Example input: "2026-11|settled=false|12:3,15:1".
//
// Reopening a month and settling it again with no bill changed gives the
// version it had when first settled. That is accepted: the bills and the
// recorded figures are the same, so a person who reviewed that version saw
// what is there now.
func monthVersion(m months.Month, settled bool, bills []Entry) string {
	sorted := slices.Clone(bills)
	slices.SortFunc(sorted, func(a, b Entry) int { return cmpInt64(a.ID, b.ID) })
	parts := make([]string, 0, len(sorted))
	for _, b := range sorted {
		parts = append(parts, strconv.FormatInt(b.ID, 10)+":"+strconv.FormatInt(b.Revision, 10))
	}
	sum := sha256.Sum256([]byte(m.String() + "|settled=" + strconv.FormatBool(settled) + "|" + strings.Join(parts, ",")))
	return hex.EncodeToString(sum[:])
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// GetMonth returns one month of the group, read in one snapshot. A month
// that is not valid is a ValidationError on "month". A month with no bills
// that is not settled is an empty view with the blocker "no bills".
func (s *Service) GetMonth(ctx context.Context, actor money.PersonID, groupID int64, m months.Month) (MonthView, error) {
	var v MonthView
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		if err := checkMonth(m); err != nil {
			return err
		}
		var err error
		v, err = s.monthViewIn(ctx, tx, groupID, m)
		return err
	})
	return v, err
}

// monthViewIn builds the view of month m in tx. GetMonth calls it in a read
// snapshot; SettleMonth and ReopenMonth call it in their write transaction,
// so what they check and record is what the view shows.
func (s *Service) monthViewIn(ctx context.Context, tx pgx.Tx, groupID int64, m months.Month) (MonthView, error) {
	v := MonthView{Month: m, Bills: []Entry{}, Balances: []money.Balance{}, Transfers: []money.Transfer{}}
	bills, err := s.monthBills(ctx, tx, groupID, m)
	if err != nil {
		return v, err
	}
	v.Bills = bills

	var (
		settledAt time.Time
		settledBy int64
		recorded  []byte
	)
	err = tx.QueryRow(ctx, `select settled_at, settled_by, transfers from settled_months where group_id = $1 and month = $2`,
		groupID, m.FirstDay()).Scan(&settledAt, &settledBy, &recorded)
	settled := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return v, fmt.Errorf("load settled month: %w", err)
	}

	members, err := groupMembers(ctx, tx, groupID)
	if err != nil {
		return v, err
	}
	people := make([]money.PersonID, 0, len(members))
	for p := range members {
		people = append(people, p)
	}
	var splits []money.BillSplit
	for _, b := range bills {
		if b.Actual != nil {
			splits = append(splits, money.BillSplit{Payer: b.Payer, Amount: *b.Actual, Portions: b.Portions})
		}
	}
	if v.Balances, err = money.Balances(people, splits); err != nil {
		return v, fmt.Errorf("month balances: %w", err)
	}

	if settled {
		by, err := loadMember(ctx, tx, settledBy)
		if err != nil {
			return v, err
		}
		tr, err := decodeTransfers(recorded)
		if err != nil {
			return v, err
		}
		v.Settled = &Settlement{At: settledAt, By: by, Transfers: tr}
		v.Transfers = tr
	} else if v.Transfers, err = money.FewestTransfers(v.Balances); err != nil {
		return v, fmt.Errorf("month transfers: %w", err)
	}

	var earlier, later bool
	if err := tx.QueryRow(ctx, `
		select exists (select 1 from split_entries b where b.group_id = $1 and b.deleted_at is null and b.month < $2
			and not exists (select 1 from settled_months sm where sm.group_id = b.group_id and sm.month = b.month)),
			exists (select 1 from settled_months where group_id = $1 and month > $2)`,
		groupID, m.FirstDay()).Scan(&earlier, &later); err != nil {
		return v, fmt.Errorf("check neighbor months: %w", err)
	}
	switch {
	case settled:
		v.SettleBlocker = blockerSettled
	case earlier:
		v.SettleBlocker = blockerEarlier
	case len(bills) == 0:
		v.SettleBlocker = blockerNoBills
	}
	v.CanSettle = v.SettleBlocker == ""
	v.CanReopen = settled && !later
	if !settled {
		all, err := settledMonths(ctx, tx, groupID)
		if err != nil {
			return v, err
		}
		to := nextOpen(m, all)
		v.MoveTo = &to
	}
	v.Version = monthVersion(m, settled, bills)

	ids := slices.Clone(people)
	for _, b := range bills {
		ids = append(ids, b.Payer)
		for _, p := range b.Portions {
			ids = append(ids, p.Person)
		}
	}
	for _, b := range v.Balances {
		ids = append(ids, b.Person)
	}
	for _, t := range v.Transfers {
		ids = append(ids, t.From, t.To)
	}
	if v.Settled != nil {
		ids = append(ids, v.Settled.By.ID)
		for _, t := range v.Settled.Transfers {
			ids = append(ids, t.From, t.To)
		}
	}
	if v.People, err = LoadPeople(ctx, tx, ids); err != nil {
		return v, err
	}
	return v, nil
}

// LoadPeople loads the people with the given IDs, whether or not they are
// still in any group, ordered by ID. A repeated ID gives one entry. It never
// returns nil.
func LoadPeople(ctx context.Context, q querier, ids []money.PersonID) ([]Member, error) {
	raw := make([]int64, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, int64(id))
	}
	slices.Sort(raw)
	raw = slices.Compact(raw)
	rows, err := q.Query(ctx, `select id, display_name, coalesce(picture_url, '') from people
		where id = any($1) order by id`, raw)
	if err != nil {
		return nil, fmt.Errorf("load people: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanMember)
	if err != nil {
		return nil, fmt.Errorf("load people: %w", err)
	}
	if out == nil {
		out = []Member{}
	}
	return out, nil
}

// monthBills loads the bills of a month that are not deleted: overdue
// first, then by date descending, then by ID.
func (s *Service) monthBills(ctx context.Context, q querier, groupID int64, m months.Month) ([]Entry, error) {
	rows, err := q.Query(ctx, `select id from split_entries where group_id = $1 and month = $2 and deleted_at is null order by id`,
		groupID, m.FirstDay())
	if err != nil {
		return nil, fmt.Errorf("list month bills: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list month bills: %w", err)
	}
	out := make([]Entry, 0, len(ids))
	for _, id := range ids {
		b, err := s.loadEntryIn(ctx, q, groupID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		switch {
		case a.Overdue != b.Overdue:
			if a.Overdue {
				return -1
			}
			return 1
		case !a.Date.Equal(b.Date):
			return b.Date.Compare(a.Date)
		}
		return cmpInt64(a.ID, b.ID)
	})
	return out, nil
}

// loadMember loads a person as a Member, whether or not they are still in
// any group.
func loadMember(ctx context.Context, q querier, id int64) (Member, error) {
	var m Member
	err := q.QueryRow(ctx, `select id, display_name, coalesce(picture_url, '') from people where id = $1`, id).
		Scan(&m.ID, &m.Name, &m.PictureURL)
	if err != nil {
		return Member{}, fmt.Errorf("load person %d: %w", id, err)
	}
	return m, nil
}

// ListMonths returns the months of the group that have bills or are
// settled, newest first. A settled month carries its settlement and the
// people it names. One query reads the months and settlements, and one more
// names everyone the settlements refer to.
func (s *Service) ListMonths(ctx context.Context, actor money.PersonID, groupID int64) ([]MonthSummary, error) {
	out := []MonthSummary{}
	err := s.read(ctx, actor, groupID, func(tx pgx.Tx) error {
		today := months.Today(s.now(), s.loc)
		rows, err := tx.Query(ctx, `
			select t.month, t.settled, t.bills, t.overdue, sm.settled_at, sm.settled_by, sm.transfers from (
				select month, bool_or(settled) as settled, sum(bills)::int as bills, sum(overdue)::int as overdue from (
					select month, false as settled, count(*) as bills,
						count(*) filter (where actual_cents is null and bill_date < $2) as overdue
					from split_entries where group_id = $1 and deleted_at is null group by month
					union all
					select month, true, 0, 0 from settled_months where group_id = $1
				) u group by month
			) t left join settled_months sm on sm.group_id = $1 and sm.month = t.month
			order by t.month desc`, groupID, today)
		if err != nil {
			return fmt.Errorf("list months: %w", err)
		}
		var ids []money.PersonID
		for rows.Next() {
			var (
				d        time.Time
				x        MonthSummary
				at       *time.Time
				by       *int64
				recorded []byte
			)
			if err := rows.Scan(&d, &x.Settled, &x.BillCount, &x.OverdueCount, &at, &by, &recorded); err != nil {
				rows.Close()
				return fmt.Errorf("list months: %w", err)
			}
			x.Month = months.Of(d)
			if at != nil && by != nil {
				tr, err := decodeTransfers(recorded)
				if err != nil {
					rows.Close()
					return err
				}
				x.Settlement = &SettledSummary{At: *at, By: money.PersonID(*by), Transfers: tr}
				ids = append(ids, x.Settlement.By)
				for _, t := range tr {
					ids = append(ids, t.From, t.To)
				}
			}
			out = append(out, x)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("list months: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		people, err := LoadPeople(ctx, tx, ids)
		if err != nil {
			return err
		}
		byID := make(map[money.PersonID]Member, len(people))
		for _, p := range people {
			byID[p.ID] = p
		}
		for i := range out {
			st := out[i].Settlement
			if st == nil {
				continue
			}
			named := []money.PersonID{st.By}
			for _, t := range st.Transfers {
				named = append(named, t.From, t.To)
			}
			slices.Sort(named)
			named = slices.Compact(named)
			out[i].People = make([]Member, 0, len(named))
			for _, id := range named {
				if p, ok := byID[id]; ok {
					out[i].People = append(out[i].People, p)
				}
			}
		}
		return nil
	})
	return out, err
}
