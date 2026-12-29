# myFi

myFi is a self-hosted finance app for one family. It splits shared bills between 2 to 4 people and settles them each month. It shows how much money you have, what is due on cards and loans, and where your balances go if you keep to your Spending Budget.

- Put people in split groups, for example "House".
- Give each bill type a percentage per person, for example 50/50 for the mortgage.
- Add each bill once, with its Repeat. Bills lists what is due, what is overdue and what is paid, with your card and loan payments.
- Split a bill, one transaction, or a loan's payment with a group.
- At month end, myFi shows the fewest transfers that settle the month. Mark the month settled once the money has moved.
- Every change to a bill is in the group's history.
- Connect your banks through SimpleFIN Bridge. myFi syncs balances and transactions once a day, and when you tap Sync now.
- Add manual accounts for banks SimpleFIN Bridge cannot reach. myFi predicts their balances, and you confirm or adjust each prediction.
- Set your finance days. Overview shows what is due on each one and whether it is covered.
- On each finance day, work through one checklist per group of accounts: confirm balances, compare spending with the amount you set, see what to pay before the next finance day, and look 12 months ahead to the lowest balance.
- Enter pay as a schedule and yearly bills with their dates. The look-ahead counts both on their dates.
- Link bank transactions to bills and to card and loan payments. myFi links what is certain and asks about the rest.
- Every account is private until you share it, with view or edit rights per person.
- Connect an AI app, such as Claude Code, to read your data, and to make changes if you allow it. Each person has two switches in Profile, both off until turned on. Changes made through an AI app show in history with (AI) after the name.

All amounts are US dollars. myFi tracks numbers. It does not give financial advice.

## Run it

myFi is one container image: `ghcr.io/reignbock/myfi`. It needs:

- PostgreSQL.
- An OIDC provider for sign-in.
- A reverse proxy that ends TLS.

1. Set up the OIDC client and groups as [docs/deploy.md](docs/deploy.md#oidc-client-setup) describes.
2. Set the `MYFI_*` environment variables from the settings table in [docs/deploy.md](docs/deploy.md).
3. For bank sync, set the encryption key `MYFI_ENCRYPTION_KEY` as [Bank sync](docs/deploy.md#bank-sync) describes.
4. Start the image with the [compose example](docs/deploy.md#compose-example) (also as a file: [docs/compose.yaml](docs/compose.yaml)), or with your own orchestrator.
5. Open the public URL and sign in.

myFi creates its database tables when it starts.

## Sign-in

myFi has no passwords of its own. People sign in through your OIDC provider. The provider must:

- Support the authorization code flow with a confidential client.
- Send each user's groups in a claim.
- Issue access tokens for the API as signed JWTs, if you use the API.
- Let you register a public client with a fixed callback URL, and issue access tokens for the MCP resource, if you use AI apps. [docs/deploy.md](docs/deploy.md#ai-apps-mcp) has the steps.

Members of the user groups use myFi. Members of the admin groups manage it and see no financial data.

## API

The user guide is at <https://reignbock.github.io/myfi/>. Every screen uses the same HTTP API; the API docs are at <https://reignbock.github.io/myfi/api/>.

## License

MIT. See [LICENSE](LICENSE).
