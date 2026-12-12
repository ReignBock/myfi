# myFi

myFi is a self-hosted finance app for one family. This version splits shared bills between 2 to 4 people and settles them each month.

- Put people in split groups, for example "House".
- Give each bill type a percentage per person, for example 50/50 for the mortgage.
- Enter bills from a phone. A recurring bill shows its expected amount until someone records the actual amount.
- At month end, myFi shows the fewest transfers that settle the month. Mark the month settled once the money has moved.
- Every change to a bill is in the group's history.

All amounts are US dollars. myFi tracks numbers. It does not give financial advice.

## Run it

myFi is one container image: `ghcr.io/reignbock/myfi`. It needs:

- PostgreSQL.
- An OIDC provider for sign-in.
- A reverse proxy that ends TLS.

1. Set up the OIDC client and groups as [docs/deploy.md](docs/deploy.md#oidc-client-setup) describes.
2. Set the `MYFI_*` environment variables from the settings table in [docs/deploy.md](docs/deploy.md).
3. Start the image with the [compose example](docs/deploy.md#compose-example), or with your own orchestrator.
4. Open the public URL and sign in.

myFi creates its database tables when it starts.

## Sign-in

myFi has no passwords of its own. People sign in through your OIDC provider. The provider must:

- Support the authorization code flow with a confidential client.
- Send each user's groups in a claim.
- Issue access tokens for the API as signed JWTs, if you use the API.

Members of the user groups use myFi. Members of the admin groups manage it and see no financial data.

## API

Every screen uses the same HTTP API. The API docs are at <https://reignbock.github.io/myfi/>.

## License

MIT. See [LICENSE](LICENSE).
