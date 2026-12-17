package accounts

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReignBock/myfi/internal/money"
)

// DateSettings is how a person sees dates and times in the app. The pages
// format every date and time with them; the server keeps them so they follow
// the person to every device.
type DateSettings struct {
	DateFormat string // one of DateFormats
	Clock      string // one of Clocks
}

// DateFormats are the date formats a person can pick, the default first.
var DateFormats = []string{"mdy-short", "dmy-short", "mdy-slash", "dmy-slash", "iso"}

// Clocks are the clocks a person can pick, the default first.
var Clocks = []string{"12h", "24h"}

// DefaultDateSettings is what a person sees until they choose. An
// administrator always sees it.
var DefaultDateSettings = DateSettings{DateFormat: DateFormats[0], Clock: Clocks[0]}

// DateSettings returns the actor's date settings.
func (s *Service) DateSettings(ctx context.Context, actor money.PersonID) (DateSettings, error) {
	var d DateSettings
	err := s.db.QueryRow(ctx, `select date_format, clock from people where id = $1`, int64(actor)).
		Scan(&d.DateFormat, &d.Clock)
	if errors.Is(err, pgx.ErrNoRows) {
		return DateSettings{}, ErrNotFound
	}
	if err != nil {
		return DateSettings{}, fmt.Errorf("read date settings: %w", err)
	}
	return d, nil
}

// SetDateSettings saves the actor's date settings. They are a display choice,
// not a change to anyone's data, so no history records them.
func (s *Service) SetDateSettings(ctx context.Context, actor money.PersonID, d DateSettings) error {
	if !slices.Contains(DateFormats, d.DateFormat) {
		return &ValidationError{Field: "dateFormat", Message: "Choose one of the date formats."}
	}
	if !slices.Contains(Clocks, d.Clock) {
		return &ValidationError{Field: "clock", Message: "Choose a 12-hour or 24-hour clock."}
	}
	tag, err := s.db.Exec(ctx, `update people set date_format = $2, clock = $3 where id = $1`,
		int64(actor), d.DateFormat, d.Clock)
	if err != nil {
		return fmt.Errorf("set date settings: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
