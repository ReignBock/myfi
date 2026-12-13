-- +goose Up
-- A sync window longer than 90 days asks for its newest 90 days at once. The
-- older part is a gap, from gap_from to gap_until, that backfill requests
-- fill newest first. Both are null when there is no gap.
alter table simplefin_connections
    add column gap_from  timestamptz,
    add column gap_until timestamptz,
    add constraint simplefin_connections_gap_check
        check ((gap_from is null) = (gap_until is null) and (gap_from is null or gap_from < gap_until));
