-- +goose Up
-- How each person sees dates and times in the app. date_format picks one of
-- five forms of a date; clock picks a 12-hour or 24-hour clock.
alter table people
    add column date_format text not null default 'mdy-short'
        check (date_format in ('mdy-short', 'dmy-short', 'mdy-slash', 'dmy-slash', 'iso')),
    add column clock text not null default '12h'
        check (clock in ('12h', '24h'));

comment on column people.date_format is 'mdy-short: Dec 17, 2026. dmy-short: 17 Dec 2026. mdy-slash: 12/17/2026. dmy-slash: 17/12/2026. iso: 2026-12-17.';
comment on column people.clock is '12h: 12:55 AM. 24h: 00:55.';
