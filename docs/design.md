# myFi design

What myFi is, whom it serves, and the decisions that shape it. This file describes the app as it is today. Change it in the same pull request as the behaviour it describes.

- How to use each screen: `docs/user`.
- Exact money rules, with their tests: `.claude/skills/money-rules/SKILL.md`.
- How screens look and read: `.claude/skills/screen-design/SKILL.md` and `.claude/skills/ui-conventions/SKILL.md`.
- Settings and deployment: `docs/deploy.md`.
- Designs approved but not built: `docs/superpowers/specs`.

Items marked **(open)** were chosen by the builder and may be revisited. Everything else is the owner's decision: ask before changing it.

## 1. Intent

myFi is a self-hosted finance app for one family. It replaces a spreadsheet and visits to each bank's website. It answers:

- How much money is there now?
- What has to be paid before the next time I sit down to do the finances?
- Where do the balances go if we keep to our Spending Budget?
- Who owes whom for shared bills?

Success means the family uses it. When a family member wants a change, the owner builds it. Nobody gets told "that's how it works." Code quality serves that: small changes must be quick and safe to ship.

## 2. Non-goals and anti-goals

**Non-goals**

- Financial advice. myFi shows numbers and warns about dates and shortfalls. It does not say what to do with money.
- Moving money.
- Currencies other than US dollars. An account in another currency is listed, shows its amounts in that currency, and counts in no total (open).
- Investments, taxes, spending categories, and money set aside in buckets.
- Learning pay or bills from past transactions. People enter them; myFi matches what arrives.
- Notifications outside the app.
- Import from other finance apps.

**Anti-goals: a failure even if it works**

- The family stops using it because it is slow, clumsy, or confusing.
- Money math wrong by a cent, or a difference that is hidden.
- The same money counted twice.
- An estimate shown as a fact.
- A total that does not open to the transactions behind it.
- Private data shown to someone it was not shared with.
- A problem nobody sees, such as a broken bank connection.
- An amount or a link that changes with no trace and no undo.

## 3. People and sign-in

- Sign-in is OIDC only. myFi has no passwords or tokens of its own. Group membership decides who is a person and who is an administrator, and is checked at every sign-in and on every token that carries groups.
- A person sees their own data and what others share with them. Connecting a bank is optional: a person can use myFi for shared bills only.
- An administrator is a separate login with no finances. They list people, relink a sign-in ID, remove and restore access, and see the instance's health and the administrator log. This list, and that a login in both groups gets administrator access only, are open. No administrator page shows an amount.
- People are keyed by the provider's `sub`.
- Removing a person's access keeps their data and history. Their accounts stop syncing. Accounts they shared stay visible to the people they shared them with (open).

## 4. Shared bills

- A split group has up to 4 people with equal rights. Its creator is the first member. A person can be in several.
- A bill type has a default percentage per member, which add up to 100%. A bill copies them, or takes its own. Later changes to the type or the members never change a bill already entered (open).
- A recurring bill makes one expected bill per period. It keeps the expected amount next to the actual one and shows the difference. An expected bill past its date is overdue.
- Each month settles with the fewest transfers. Months settle in order. A settled month is locked, and only the latest one can be reopened (open). Settling moves every bill with no actual amount to the next unsettled month (open).
- The amount of a bill comes from its linked transactions when it has any. It cannot be typed over while a link exists (open). A bill has one payer, so all its linked transactions come from one person's accounts (open).

## 5. Accounts

- **Kinds:** checking, savings, credit card, loan, 0% promotion. A card can also hold 0% promotions, because some lenders put them inside a card account.
- **Synced:** SimpleFIN Bridge sends balances and transactions. The bank is the source of truth: nobody can edit a synced date, amount, description, or balance. A synced account takes expected transactions, not typed ones.
- **Manual:** the person enters a starting balance and adds transactions. For a card, loan or promotion myFi predicts the balance after each due date. The person confirms or adjusts it. A prediction is an estimate until then.
- **Both sides of a payment:** a transaction typed on a manual account can name the other account. A manual one gets the opposite transaction, linked. A synced checking or savings account gets an expected transaction, which the bank's own transaction of the same amount replaces when it arrives. A synced card, loan or promotion gets a linked payment. Either way the money counts once.
- **Sync:** once a day at a random minute, and on Sync now, at most every 15 minutes and 10 times a day per connection. SimpleFIN Bridge allows 24 requests a day, 90 days each. A first sync reads back as far as the bank allows, over several days when needed.
- SimpleFIN sends no due dates, rates, minimum payments, or login page. People enter those.
- **Linked payments** to a manual account show in its Transactions. There is no separate list of payments.
- **Loan types:** mortgage, auto, student, personal, other (open). Escrow is offered on a mortgage only.
- **Removing an account** deletes it, its transactions and its history, and cannot be undone. Transactions linked to a shared bill or to a payment on another account stay there as a record. A later sync does not bring the account back.

## 6. Sharing and privacy

- Every account is private until its owner shares it with a person, to view or to edit.
- View: see the account and add comments. Edit: also link, confirm, change details, and add transactions. Owner only: the bank connection, sharing, hiding, removing.
- A transaction linked to a shared bill is visible to the group's members: its date, amount, description and account name. Nothing else from the account is.
- One person connects a joint account and shares it. myFi does not look for the same account connected twice.
- An action that needs both accounts needs edit rights on both (open).

## 7. Finance days

- A finance day is a day of the month on which a person does their finances. It is not a payday. Each person sets their own, and the viewer's own days decide, also on shared accounts.
- An amount due belongs to the last finance day before its due date. Pay counts toward the first finance day on or after its date. Bills round down, pay rounds up.
- Income is set up on its own screen, not on the finance day. Pay due on a weekend or a Federal Reserve holiday comes the business day before (the default) or after, or keeps its date. Employers differ, so this is a setting on each income. The holidays are worked out by rule for any year, so nobody has to import a calendar.
- The current finance day is the latest one on or before today. Past days and the next one can be viewed, not changed. Later days are not shown, because most of their amounts would be guesses.
- A past finance day is worked out from today's data. Nothing is stored per finance day, and nothing has to be marked done (open).

**Panels.** A budget belongs to a group of accounts that exactly the same people can see: Personal, and one per set of people. A panel has a Spending Budget per period, the pay into its accounts, and a default paying account. Anyone with edit rights on all its accounts can change them.

**Spending** is money out of the panel's accounts and charges on its cards, on the day of the purchase. Transfers, card and loan payments, shared bills, and transactions linked to an expected one do not count. A possible transfer or bill payment that is not linked is listed for the person to link. A shared bill counts as each person's share, under Bills, whoever paid it. The look-ahead follows the cash instead: the panel that pays loses the whole amount, so its balances match the bank (open).

**The look-ahead** runs 12 months (open). It starts from today's checking and savings, adds pay, and takes off amounts due, bills, expected transactions and the Spending Budget. For the current period it takes off only what is left of the budget, plus card charges not yet covered by an amount due. It marks the lowest day and its largest item. It is how the family saves for a yearly bill: the bill sits on its date, and the lowest point shows whether there is enough.

## 8. Amounts due

- A card's payment follows its setting: in full by the due date (the default), in full every finance day, or a set amount each month. A planned payment for one date wins. People pay cards differently, so this is a setting and not a rule.
- Paid means linked payments, oldest amount first, each cent once. An uncovered amount past its date stays overdue until it is paid or marked Paid another way.
- A 0% promotion is paid off a set number of days before it ends, 30 to start with. The payoff replaces that month's payment. The warning starts 30 days before the payoff date, and says what the back-interest would be if a balance were left. Back-interest is always an estimate, because lenders do not state it. A promotion's payment may be $0.

## 9. Linking

myFi links what is certain, asks when it is not, and every link can be undone.

| A transaction links to | On its own when | Otherwise |
| --- | --- | --- |
| An expected transaction | It is a synced charge, the only fit, within 7 days and 20% (open) | Suggested |
| Pay | It is a synced deposit, the only fit, within 7 days and 20% | Suggested, or asked for on the finance day |
| A shared bill, or a card, loan or promotion payment | The person turned on auto-confirm for that recurring bill or account, and it is the only fit. A payment also needs the exact amount or a description linked before | Suggested |
| The other side of a transfer | It arrives with the same amount for a transaction that named this account | Suggested |

- A charge within 1% of its expected transaction is paid. Nothing to tap. A larger difference waits for one answer: what to expect next time, or Got it for a one-off. A recurring shared bill offers its new amount after any difference.
- A repeating amount changes only when a person says so.
- Pending transactions are never linked. Banks change them when they post (open).
- A transaction links whole, never in part (open).
- A payment to an account in another currency counts for what arrived there, in that currency. A linked transfer says how much, or else the person does.
- A transaction whose link a person removed is not linked by itself again. It goes back to the suggestions. A rejected suggestion does not return.
- Pay that has not arrived counts for 7 days after its date, then stops.

## 10. Attention

- An **alert** (red circle) means something went wrong or a date passed: an overdue payment, a promotion past its date with a balance, a sync that failed, a bank that is disconnected.
- A **warning** (yellow triangle) means an answer or a check is needed: a possible link, a different amount, a balance to confirm, late pay, a payoff coming up, savings that will not cover it, a rate that may have changed, missing details.
- Suggestions lists all of them. Overview names the alerts and counts the warnings. Each button opens the control that handles the item.
- The server builds the list, so the pages, the API and AI apps agree on it.
- Payoff, savings and rate warnings go to everyone who can see the account, and each person dismisses them for themselves. Bank problems and a new account's kind go to the owner of the account. Every other item goes only to people who can edit the account.
- An overdue shared bill is not in the list. It shows on Splits and Finance day (open).

## 11. Loans and savings

- A loan's page splits each payment into principal, interest and escrow, from real balances where they exist and from the rate where they do not. It shows interest paid and to come, and every payment to the end of the loan.
- Pay faster or save compares both choices on the day paying faster ends the loan, with the same money spent every month. It compares money in hand on one date and guesses nothing after it. Taxes are left out.
- A savings rate is typed as an APY with the date it took effect. On a synced account a person marks the bank's interest payment once, and myFi recognizes the later ones. From the newest one it works out the rate the bank paid, and warns when that differs from the typed rate by more than 0.10 points. On a manual account each interest payment is marked, and no check runs.
- The savings check takes the 0% payoffs, in date order, from the balances of the savings accounts the viewer can see. The approved savings deposits design replaces this check.

## 12. History

- Every change to shared or financial data records who made it, when, and the values before and after. Display settings and dismissed warnings are not recorded. A change made through an AI app is marked AI.
- A recorded amount keeps the currency it was in then. An older record without one is in US dollars when nothing in the database is in another currency. Otherwise it is in US dollars when it belongs to a manual account in dollars, or to a bill that the record says is paid from one. Any other says that its currency is not known. Amounts of groups and panels are always in US dollars.
- An account, a group and a panel each show their own changes. Profile shows changes to the person's finance days and AI switches. History in the sidebar shows everything the person can see.
- A link to an expected transaction or to pay that myFi makes by itself names myFi. One made through a person's auto-confirm, or for the other side of a transaction they typed, names that person.

## 13. API and AI apps

- `api/openapi.yaml` is the contract. Every screen uses the same documented API.
- An API token is a JWT from the OIDC provider and always acts as one person.
- MCP at `/mcp` is a second front for the same services, with the same rights, validation and history. Every API operation has a tool, or a reason in `internal/mcp/excluded.go`.
- Each person has two switches, Allow AI access and Allow changes, both off at first. Only the app changes them, and they are read on every request. They cover `/mcp` only: an API token a person gets for their own script skips them on purpose (open). A token for one is refused by the other.
- Tools take dollars and percentages as text, such as "1234.56", so a model cannot get the unit wrong. There are few tools, with plain names.
- Setup tokens and bank addresses with credentials never pass through MCP. myFi does not read documents or run a model.
- AI apps sign in with one public client registered ahead of time. Client ID Metadata Documents were the first choice, but the provider in use did not offer them.

## 14. Technology

- **Go** holds the data, the money math and the API. **Svelte** with TypeScript makes the pages, an installable web app. Go compiled to WebAssembly was rejected: it adds megabytes to the first load.
- **PostgreSQL** is the only state. Migrations only go forward and run at start.
- One image serves both. It runs as a non-root user, reads its settings from environment variables (secrets also from `*_FILE`), listens on one HTTP port with health and readiness endpoints, and writes structured logs to standard output. TLS ends at the reverse proxy.
- Bank access addresses are sealed with `MYFI_ENCRYPTION_KEY`. They are never logged, shown, or sent through the API.
- The Content Security Policy blocks inline styles. No component library is used, because most set them.
- Offline, the app shows the last data it loaded and says so. Changes need a connection.

## 15. Checks on every pull request

- Formatting and linting: `golangci-lint` with `gosec`, Prettier, ESLint, `svelte-check`, Redocly.
- Go tests with the race detector and a real PostgreSQL. Money math has table tests and property tests, written before the screen that shows it.
- Vitest for page logic. Playwright on phone and desktop sizes, dark and light.
- Generated code matches `api/openapi.yaml`. Every API operation has an MCP tool or a reason.
- CodeQL, `govulncheck` on the binary in the image, `npm audit` on the shipped packages, and Trivy on the image.
- The check and end-to-end jobs run inside `nix develop`, so their tools match the development shell. The npm Playwright version matches the browsers from nixpkgs.
- Pull requests are squash merged. The title decides the release, which publishes a tag, the image and the documentation site.
