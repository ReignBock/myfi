-- +goose Up
comment on column bill_dues.unshared is 'This due date stays out of the splits of its bill. On a bill that a person entered, a member took its split entry out, and a split that the owner starts later shares it again. On the bill of an account''s payment, another bill has that month, and it stays out for good.';
