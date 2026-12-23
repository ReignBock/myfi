# Connect an AI app

An AI app, such as Claude Code, can read your myFi data and, if you allow it, add and change things. It sees exactly what you see, and nothing else.

## Turn on AI access

1. Open Profile and find AI access.
2. Turn on Allow AI access.
3. To let the AI app make changes, turn on Allow changes.

Both switches are off until you turn them on. Each person has their own.

With Allow changes off, the AI app can only read. A switch takes effect on the next request the AI app makes.

## Connect the app

1. Ask whoever runs myFi for the client ID.
2. On your computer, run this command. Replace the client ID and the address with yours: `claude mcp add --transport http --client-id <client ID> --callback-port 8765 myfi https://myfi.example.com/mcp`
3. In Claude Code, run `/mcp`, choose myfi, and choose Authenticate.
4. The app opens your browser. Sign in with your family's sign-in service.
5. Approve the access.

To connect again, or to approve a different set of rights, run the same steps.

## What the AI app can do

- Read bills, groups, accounts, transactions, amounts due, and the finance day with its look-ahead.
- With Allow changes on, add and change bills and accounts, link transactions, settle months, and set Spending Budgets, pay, and expected transactions.
- Add a loan or card in one step from a document you give it.

An AI app cannot connect or disconnect a bank, and it cannot change these switches. Do those in myFi.

## See what the AI app changed

Profile lists your own changes under Changes. These are your finance days, your AI access switches, and changes to your Personal budget panel.

Group History and an account's History list the rest: groups, members, bill types, bills, recurring bills, auto-confirm, comments, and rejected suggestions.

A change made through an AI app shows your name with (AI) after it, for example Jordan (AI).
