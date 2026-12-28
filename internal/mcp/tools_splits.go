package mcp

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ReignBock/myfi/internal/money"
	"github.com/ReignBock/myfi/internal/months"
	"github.com/ReignBock/myfi/internal/splits"
)

// Arguments. Write tools take amounts as dollar strings and rates and shares
// as percent strings, parsed exactly by internal/money. A refused value names
// its argument, as a service's validation error does.

// signedDollars is the refusal for an amount that may carry a sign.
const signedDollars = "Write the amount in dollars, like 1234.56 or -1234.56."

// dollarsArg reads a positive dollar amount.
func dollarsArg(name, s string) (money.Cents, error) {
	c, err := money.ParseDollars(s)
	if err != nil {
		return 0, toolMessage(name + ": " + err.Error())
	}
	return c, nil
}

// optDollarsArg reads a dollar amount that may be left out: "" is nil.
func optDollarsArg(name, s string) (*money.Cents, error) {
	if s == "" {
		return nil, nil
	}
	c, err := dollarsArg(name, s)
	return &c, err
}

// signedRange is the refusal for a signed amount written right but too large.
const signedRange = "Enter an amount from -999,999,999.99 to 999,999,999.99."

// dollarsForm is the form money.ParseDollars reads (plan Task 5), without
// its range check.
var dollarsForm = regexp.MustCompile(`^\$?(\d{1,3}(,\d{3})+|\d+)(\.\d{1,2})?$`)

// signedDollarsArg reads an amount with the bank's sign: a "-" right before
// the amount makes it negative, as in "-50" or "-$50". A space after the
// sign, as in "- 50", is refused. A well-written amount past the largest
// gets the range in its refusal; anything else gets the expected form.
func signedDollarsArg(name, s string) (money.Cents, error) {
	t := strings.TrimSpace(s)
	abs, negative := strings.CutPrefix(t, "-")
	if negative && abs != strings.TrimSpace(abs) {
		return 0, toolMessage(name + ": " + signedDollars)
	}
	c, err := money.ParseDollars(abs)
	if err != nil {
		if dollarsForm.MatchString(strings.TrimSpace(abs)) {
			return 0, toolMessage(name + ": " + signedRange)
		}
		return 0, toolMessage(name + ": " + signedDollars)
	}
	if negative {
		c = -c
	}
	return c, nil
}

// percentArg reads a percent such as "12.99".
func percentArg(name, s string) (money.RateBP, error) {
	r, err := money.ParsePercent(s)
	if err != nil {
		return 0, toolMessage(name + ": " + err.Error())
	}
	return r, nil
}

// optPercentArg reads a percent that may be left out: "" is nil.
func optPercentArg(name, s string) (*money.RateBP, error) {
	if s == "" {
		return nil, nil
	}
	r, err := percentArg(name, s)
	return &r, err
}

// dateArg reads a YYYY-MM-DD date. "" is the zero date, which the services
// refuse with their own message.
func dateArg(name, s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	d, err := time.Parse(dateOnly, s)
	if err != nil {
		return time.Time{}, toolMessage(name + ": Enter a date as YYYY-MM-DD.")
	}
	return d, nil
}

// optDateArg reads a date that may be left out: "" is nil.
func optDateArg(name, s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	d, err := dateArg(name, s)
	return &d, err
}

// monthArg reads a YYYY-MM month.
func monthArg(name, s string) (months.Month, error) {
	m, err := months.Parse(s)
	if err != nil {
		return months.Month{}, toolMessage(name + ": Enter a month as YYYY-MM.")
	}
	return m, nil
}

// badAction is the refusal for an action the tool does not have.
func badAction(choices string) toolMessage {
	return toolMessage("action: Choose " + choices + ".")
}

// portionIn is one person's share, as a percent.
type portionIn struct {
	PersonID int64  `json:"person_id"`
	Percent  string `json:"percent" jsonschema:"the person's share in percent, such as 50 or 33.34"`
}

// portionsArg reads shares. Nil stays nil.
func portionsArg(in []portionIn) ([]money.Portion, error) {
	if in == nil {
		return nil, nil
	}
	out := make([]money.Portion, 0, len(in))
	for i, p := range in {
		r, err := percentArg(fmt.Sprintf("portions[%d].percent", i), p.Percent)
		if err != nil {
			return nil, err
		}
		out = append(out, money.Portion{Person: money.PersonID(p.PersonID), BP: money.BasisPoints(r)})
	}
	return out, nil
}

// enumSchema is In's input schema with each named property limited to its
// values, so the AI app sees the choices and the SDK refuses any other
// value before the tool runs. Built once at start: the SDK caches a given
// schema by its pointer. It panics on a property In does not have.
func enumSchema[In any](enums map[string][]string) *jsonschema.Schema {
	s, err := jsonschema.For[In](nil)
	if err != nil {
		panic("mcp: input schema: " + err.Error())
	}
	for name, values := range enums {
		p, ok := s.Properties[name]
		if !ok {
			panic("mcp: input schema has no property " + name)
		}
		for _, v := range values {
			p.Enum = append(p.Enum, v)
		}
		if slices.Contains(p.Types, "null") {
			p.Enum = append(p.Enum, nil)
		}
	}
	return s
}

// accountKinds are the kinds of account.
var accountKinds = []string{"checking", "savings", "card", "loan", "promotion"}

// adds marks a write tool that only adds something.
func adds() *sdk.ToolAnnotations {
	no := false
	return &sdk.ToolAnnotations{DestructiveHint: &no}
}

type createGroupIn struct {
	Name string `json:"name" jsonschema:"the group's name, such as House"`
}

var createGroupTool = Tool{Name: "create_group", Ops: []string{"createGroup"}, Write: true, Register: registerCreateGroup}

func registerCreateGroup(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Create a split group",
		Description: "Creates a bill splitting group with you as its only member. Add people with update_group.",
		Annotations: adds(),
	}, func(ctx context.Context, in createGroupIn) (groupOut, error) {
		g, err := e.d.Splits.CreateGroup(ctx, e.p.PersonID, in.Name)
		if err != nil {
			return groupOut{}, err
		}
		return toGroupOut(g), nil
	})
}

type updateGroupIn struct {
	GroupID  int64  `json:"group_id"`
	Action   string `json:"action" jsonschema:"rename, add_member, or remove_member"`
	Name     string `json:"name,omitempty" jsonschema:"rename: the new name"`
	PersonID int64  `json:"person_id,omitempty" jsonschema:"add_member and remove_member: the person, from overview's people"`
}

var updateGroupSchema = enumSchema[updateGroupIn](map[string][]string{"action": {"rename", "add_member", "remove_member"}})

var updateGroupTool = Tool{Name: "update_group", Ops: []string{"renameGroup", "addGroupMember", "removeGroupMember"},
	Write: true, Register: registerUpdateGroup}

func registerUpdateGroup(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Change a split group",
		InputSchema: updateGroupSchema,
		Description: "Changes a group (group_id from get_group). action rename needs name. action add_member and " +
			"remove_member need person_id (from overview's people). Returns the group.",
	}, func(ctx context.Context, in updateGroupIn) (groupOut, error) {
		me, id := e.p.PersonID, in.GroupID
		var g splits.Group
		var err error
		switch in.Action {
		case "rename":
			g, err = e.d.Splits.RenameGroup(ctx, me, id, in.Name)
		case "add_member":
			g, err = e.d.Splits.AddMember(ctx, me, id, money.PersonID(in.PersonID))
		case "remove_member":
			g, err = e.d.Splits.RemoveMember(ctx, me, id, money.PersonID(in.PersonID))
		default:
			return groupOut{}, badAction("rename, add_member, or remove_member")
		}
		if err != nil {
			return groupOut{}, err
		}
		return toGroupOut(g), nil
	})
}

type saveBillTypeIn struct {
	GroupID    int64       `json:"group_id"`
	Action     string      `json:"action" jsonschema:"create, update, or archive"`
	BillTypeID int64       `json:"bill_type_id,omitempty" jsonschema:"update and archive: the bill type"`
	Name       string      `json:"name,omitempty" jsonschema:"create and update: the name, such as Electric"`
	Portions   []portionIn `json:"portions,omitempty" jsonschema:"create and update: each member's default share in percent; every member once, adding up to 100"`
}

type saveBillTypeOut struct {
	BillType *billTypeOut `json:"bill_type,omitempty"`
	Archived bool         `json:"archived,omitempty"`
}

var saveBillTypeSchema = enumSchema[saveBillTypeIn](map[string][]string{"action": {"create", "update", "archive"}})

var saveBillTypeTool = Tool{Name: "save_bill_type", Ops: []string{"createBillType", "updateBillType", "archiveBillType"},
	Write: true, Register: registerSaveBillType}

func registerSaveBillType(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Save a bill type",
		InputSchema: saveBillTypeSchema,
		Description: "Creates, changes or archives a bill type of a group (group_id from get_group). " +
			"action create needs name and portions. action update needs bill_type_id, name and portions. " +
			"action archive needs bill_type_id. portions give each member's default share as a percent string " +
			"such as \"50\" or \"33.34\": every member once, adding up to 100.",
	}, func(ctx context.Context, in saveBillTypeIn) (saveBillTypeOut, error) {
		me := e.p.PersonID
		var bt splits.BillType
		var err error
		switch in.Action {
		case "create", "update":
			p, perr := portionsArg(in.Portions)
			if perr != nil {
				return saveBillTypeOut{}, perr
			}
			if in.Action == "create" {
				bt, err = e.d.Splits.CreateBillType(ctx, me, in.GroupID, in.Name, p)
			} else {
				bt, err = e.d.Splits.UpdateBillType(ctx, me, in.GroupID, in.BillTypeID, in.Name, p)
			}
		case "archive":
			if err := e.d.Splits.ArchiveBillType(ctx, me, in.GroupID, in.BillTypeID); err != nil {
				return saveBillTypeOut{}, err
			}
			return saveBillTypeOut{Archived: true}, nil
		default:
			return saveBillTypeOut{}, badAction("create, update, or archive")
		}
		if err != nil {
			return saveBillTypeOut{}, err
		}
		// Names let the model read the split back to the person. The bill
		// type is saved already, so a failed lookup only leaves them out.
		var n names
		if g, gerr := e.d.Splits.GetGroup(ctx, me, in.GroupID); gerr == nil {
			n = namesOf(g.Members)
		}
		return saveBillTypeOut{BillType: &billTypeOut{ID: bt.ID, Name: bt.Name, Portions: portionsOut(bt.Portions, n),
			Archived: bt.Archived, UseCount: bt.UseCount}}, nil
	})
}

type setMonthSettledIn struct {
	GroupID int64  `json:"group_id"`
	Month   string `json:"month" jsonschema:"the month, YYYY-MM"`
	Action  string `json:"action" jsonschema:"settle or reopen"`
	Version string `json:"version,omitempty" jsonschema:"settle: the version get_month gave for the month you reviewed"`
}

type setMonthSettledOut struct {
	MonthView *monthOut `json:"month_view"`
}

var setMonthSettledSchema = enumSchema[setMonthSettledIn](map[string][]string{"action": {"settle", "reopen"}})

var setMonthSettledTool = Tool{Name: "set_month_settled", Ops: []string{"settleMonth", "reopenMonth"}, Write: true,
	Register: registerSetMonthSettled}

func registerSetMonthSettled(s *sdk.Server, e env, t Tool) {
	writeTool(s, e, t, &sdk.Tool{
		Title:       "Settle or reopen a month",
		InputSchema: setMonthSettledSchema,
		Description: "action settle closes a month of a group and records the transfers that settle it. It needs " +
			"the version from get_month; if the month changed since, review it again. Bills with no actual amount " +
			"move to the next unsettled month. action reopen reopens the latest settled month. Returns the month.",
	}, func(ctx context.Context, in setMonthSettledIn) (setMonthSettledOut, error) {
		me := e.p.PersonID
		m, err := monthArg("month", in.Month)
		if err != nil {
			return setMonthSettledOut{}, err
		}
		if in.Action != "settle" && in.Action != "reopen" {
			return setMonthSettledOut{}, badAction("settle or reopen")
		}
		// Read first: once the month is saved, nothing may fail.
		v, err := e.d.Splits.GetMonth(ctx, me, in.GroupID, m)
		if err != nil {
			return setMonthSettledOut{}, err
		}
		targets, err := e.entryTargets(ctx, v)
		if err != nil {
			return setMonthSettledOut{}, err
		}
		switch in.Action {
		case "settle":
			v, err = e.d.Splits.SettleMonth(ctx, me, in.GroupID, m, in.Version)
		case "reopen":
			v, err = e.d.Splits.ReopenMonth(ctx, me, in.GroupID, m)
		}
		if err != nil {
			return setMonthSettledOut{}, err
		}
		return setMonthSettledOut{MonthView: toMonthOut(v, targets)}, nil
	})
}
