package accounts_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/ReignBock/myfi/internal/accounts"
)

func TestFinanceDaysPerPerson(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan, casey := f.person("Jordan"), f.person("Casey")
	got, err := f.svc.FinanceDays(f.ctx, jordan)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unset = %v, %v; want empty", got, err)
	}
	f.check(f.svc.SetFinanceDays(f.ctx, jordan, []int{15, 1}))
	f.check(f.svc.SetFinanceDays(f.ctx, casey, []int{31}))
	if got, _ := f.svc.FinanceDays(f.ctx, jordan); !reflect.DeepEqual(got, []int{1, 15}) {
		t.Fatalf("jordan = %v", got)
	}
	f.check(f.svc.SetFinanceDays(f.ctx, jordan, []int{5}))
	if got, _ := f.svc.FinanceDays(f.ctx, jordan); !reflect.DeepEqual(got, []int{5}) {
		t.Fatalf("replaced = %v", got)
	}
	if got, _ := f.svc.FinanceDays(f.ctx, casey); !reflect.DeepEqual(got, []int{31}) {
		t.Fatalf("casey = %v", got)
	}
	f.check(f.svc.SetFinanceDays(f.ctx, jordan, nil))
	if got, _ := f.svc.FinanceDays(f.ctx, jordan); len(got) != 0 {
		t.Fatalf("cleared = %v", got)
	}
}

func TestFinanceDaysRejectBadDays(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	jordan := f.person("Jordan")
	for _, bad := range [][]int{{0}, {32}, {1, 1}, {-1}} {
		var v *accounts.ValidationError
		if err := f.svc.SetFinanceDays(f.ctx, jordan, bad); !errors.As(err, &v) || v.Field != "days" {
			t.Errorf("%v: err = %v", bad, err)
		}
	}
	if err := f.svc.SetFinanceDays(f.ctx, 0, []int{1}); !isNotFound(err) {
		t.Fatalf("administrator set: %v", err)
	}
	if _, err := f.svc.FinanceDays(f.ctx, 0); !isNotFound(err) {
		t.Fatalf("administrator read: %v", err)
	}
}
