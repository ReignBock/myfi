# API

Every screen in myFi uses the same HTTP API. You can call it from your own scripts with an access token from your family's sign-in service.

The API reference is at [api/](api/index.html).

A token acts as the person it belongs to. Its permissions decide what it can do:

- `read:splits` and `write:splits` for groups, bills, and settlement.
- `read:accounts` and `write:accounts` for accounts, bank sync, links, and the overview.

[Deploy myFi](admin/deploy.md) lists the sign-in service settings that issue these tokens.
