# myFi page system: design

Status: approved by the owner on 2026-12-20. Mockup the owner approved on 2026-12-20: `2026-12-20-myfi-page-system-mockup.html`, four examples (car loan and savings account at desktop size, the Accounts list, and the car loan at iPhone size). Phone navigation mockup, shown to the owner on 2026-12-20: `2026-12-20-myfi-page-system-phone-nav.html`. Where a mockup and this text differ, this text wins (for example, the mockup's green is dropped in 5.2).

## 1. Intent

myFi's screens are built from cards: every piece of information sits in its own box, and a grid packs the boxes wherever they fit. The owner reviewed the running app on a desktop and found it cluttered and hard to read:

- Boxes of unrelated heights scatter across the page. On a loan the balance shows three times, an Escrow form sits on a car loan, and three Confirm and Adjust pairs stack under Predictions.
- Explanatory sentences fill the screens, so they read like a person's notes, not account details.
- Supplemental information (an interest chart, a rate history, settings forms) crowds out what a person opens the screen for.
- The content does not use a wide window well, the page has one flat background, and the sidebar's Groups heading looks like a link.

This design replaces cards with one page system for every screen. The owner is not a web designer and handed the visual design to Claude: apply good practice, and keep the owner's earlier ideas only where they still serve.

The people who use myFi lose track of long pages and many steps. Every choice below favours the important number first, one clear next action, short pages, and nothing to remember between screens.

## 2. Goals, non-goals, anti-goals

Goals:

- Every screen opens with what matters: an account with its key figures, a list with its totals.
- Supplemental information is one tap away (a tab, a popup, a menu item), never in the way.
- Screens read as details, not notes: labels and values, not sentences.
- One consistent look across all screens, desktop first, then iPhone.

Non-goals:

- No new features, data, API operations, or money math, with one exception the owner asked for: a loan's type (6.11). Every other figure shown already comes from the API.
- No change to sign-in, the API contract, or the MCP server.

Anti-goals (a failure even if it works):

- Information a person acts on is hidden: a prediction to confirm, a payment due, a kind to check, a warning.
- A screen that needs scrolling past supplemental material to reach the transactions.
- A redesign that breaks the Content Security Policy, offline reading, or keyboard and screen reader use.

## 3. Constraints

- The Content Security Policy blocks inline style attributes. Position and size set from script go through an element's `style` object (as the account menu does today). No component library that sets inline styles.
- Money is integer cents. Figures are formatted by the existing helpers in `web/src/lib`.
- Every screen reads the same API as today. Tabs and popups only rearrange what a screen already loads, or load the same operations later.
- Owner wording that was given as exact text keeps its exact text (the terms table in `.claude/skills/ui-conventions/SKILL.md`).
- The repository is public: mockups and docs use made-up data.

## 4. Approaches

1. **New shared components, screens moved one at a time (chosen).** Build the page surface, the key figures row, tabs, tables with a row menu, and a one-line prompt, plus new colour tokens. Move each screen in its own commit; delete Card when nothing uses it. Cost: every screen changes, and many end-to-end tests need new selectors. It fixes the structure, not only the paint.
2. **Restyle Card to look like the mockup.** Cheap, but the grid of unrelated boxes stays, and that grid is what scatters the account screens. Rejected.
3. **Adopt a component library.** Most set inline styles, which the Content Security Policy blocks, and one adds a large dependency to replace a few hundred lines of our own. Rejected.

The owner chose approach 1 on 2026-12-20.

## 5. The system

### 5.1 Shell

- The page background (the "edge") is darker than the content. The sidebar sits on the edge in its own slightly lighter shade.
- Each page's content sits on one **surface**: centered in the space beside the sidebar, at most 1280px wide, one border, 14px corner radius, 32px padding at desktop.
- Sidebar: the current page shows a raised background with a 3px accent edge on its left, not a solid accent block. The Groups heading gets a divider above it and small capitals with letter spacing, so it reads as a heading. The sidebar width rule from commit `2828403` (256px to 320px) stays.
- Phone (under 768px): the surface fills the screen with no border or radius, 16px padding. Navigation is in 5.10.

### 5.2 Colour and type tokens

Token names stay where a role stays, so existing components keep working; values change.

| Token | Role | Dark | Light |
|---|---|---|---|
| `--bg` | the edge, outside the surface | `#0a0d14` | `#e9edf2` |
| `--sidebar` (new) | sidebar | `#0d111a` | `#f4f6f9` |
| `--surface` | the page surface | `#141a26` | `#ffffff` |
| `--surface2` | raised: row hover, inputs, the current sidebar item | `#1b2231` | `#f1f4f8` |
| `--border` | dividers and outlines | `#263043` | `#e1e6ed` |
| `--text` | text | `#e8ecf3` | `#111827` |
| `--muted` | labels, notes | `#8b96ab` | `#5b6576` |
| `--accent` | links, the current tab, primary buttons | `#5b9cf5` | `#1d63d8` |
| `--on-accent` | text on accent | `#0a0d14` | `#ffffff` |
| `--attention` | Predicted, warnings, overdue | `#f0a33a` | `#a74c08` |

- The loan split colours (`--split-*`) stay as they are.
- No other colours. Deposits show a `+` sign in the text colour; the mockup's green is dropped to keep the palette to one accent and one attention colour (Claude's call).
- Every text and background pair meets WCAG AA; `web/src/lib/tokens.ts` and its test hold the same values.
- Type: Inter or the system font. Ramp: 12 (labels, notes), 14 (body, tables), 16 (section headings), 20, 24 (page titles and figures). The mockup's 22px title moves to 24 to stay on the ramp. Money and dates use tabular figures.
- Spacing stays on the 4 and 8 point scale. One radius for controls (8px), the surface's 14px, and full pills for tags.

### 5.3 Page header

Title on the left with one muted line under it (the existing note format, joined with ` -- `). Actions on the right: icon buttons for a screen's menu and `+` where they exist, or one primary button (Add account) on a list screen.

### 5.4 Key figures

A row of up to five figures in one outlined strip, each with a small label, a 24px value, and at most one short note line (for example "Due Jan 5, 2027", "of $22,000.00 borrowed"). Predicted and estimated values carry small attention-coloured text ("Predicted", "Estimate") after the value, not an outlined pill. A figure may hold one link ("Change", "By month") that opens a popup.

Phone: two columns; the first figure spans both.

### 5.5 Prompt

One line with an attention dot, a short statement, and one button, for anything waiting on the person: "3 predicted balances to confirm  [Review]", "Check this account's kind  [Check]", a savings rate warning. The button opens a popup with the full list and its actions. Several prompts stack, most urgent first. A screen with nothing waiting shows none.

### 5.6 Tabs

Tabs split a screen's supplemental material from its main view. They are links styled as tabs, each setting `?tab=<name>` on the page address, so Back, reload, and a shared link keep the open tab (Claude's call: each tab is an addressable view, so links with `aria-current` fit better than an ARIA tablist). The first tab is the default and has no `?tab=`. A screen with one view shows a section heading instead of a lone tab.

Phone: the tab strip scrolls sideways.

### 5.7 Tables and the row menu

Lists become tables: date, description (with its note in muted text on the same line), amount right-aligned, and a last column with one "..." button. The button opens a menu popup (the account menu's pattern: a native `<dialog>`, `showModal()`, the X, Escape and the shade close it) holding that row's actions: Comments, Link, Edit, Delete, Mark as interest, and so on, with the same names as today. A row action that changes what the row shows (Mark as interest, Got it) stays visible in the menu and the row updates in place.

Rows highlight on hover. Phone: each row stacks its description over its date, with the amount and the "..." on the right.

### 5.8 Sections

Inside the surface, content that is not a table (a form, the help prose, a chart) sits in a section: a 16px heading, the content, and a divider before the next section. No boxes. Sections may sit in two columns at 1600px and up where a screen has short, independent sections (Profile).

### 5.9 Popups

Unchanged from the current conventions (native dialog, drop-down from the button, the X at top right, phone width rules), plus: rarely used forms move into popups opened from a menu item, a figure's link, or a prompt.

### 5.10 Phone navigation

The owner asked Claude to redesign the phone tab bar (2026-12-20). Claude's design:

- **Bottom bar:** five places, each an icon with a label under it: Overview, Accounts, Add, Finance day, Splits. Add sits in the middle as a round accent button, raised slightly above the bar, and opens Add a bill directly, one tap as today. The current tab shows in the accent colour. The count of suggestions waiting shows as a small attention badge on Overview's icon.
- **Top bar:** "myFi" on the left; on the right, a round button with the person's initial. It opens a menu (the popup rules: the X, Escape, the shade) with the person's name and three items: Profile, History, Help.
- Why: Accounts is where the family looks most and had no tab; Profile, History, and Help are visited rarely and fit a menu; Add stays one tap and is the one obvious action.
- Desktop is unchanged: the sidebar keeps every link.

### 5.11 Copy

- Screens show labels and values. A sentence that explains what the screen shows or how a feature works moves to the matching help page (and `docs/user`), or goes.
- Allowed sentences: an empty state ("No transactions yet."), an error, a warning a person acts on, and a confirmation question.
- The owner's terms table still applies.

## 6. Screens

The car loan and the savings account are specified as the owner saw them. Other screens follow the same rules; where this section leaves a detail open, it is the builder's.

### 6.1 Account screen, every kind

- Header: name; note line "Kind -- Manual" or "Kind -- Bank, account name", plus "Synced <time>" for a synced account and "Shared by <name>, ..." when shared. `+` and the menu stay.
- Key figures by kind (below), then prompts, then tabs. Transactions is the default tab on every kind.
- The menu lists, as each applies: Account Settings, Account History, Rate History (savings), Details (cards, loans, 0% promotions: the current Details form), Escrow (loans; see 6.3). Auto-confirm, now a switch on the page, moves into Account Settings.
- Predictions become a prompt ("N predicted balances to confirm") whose Review popup holds today's Confirm and Adjust rows.
- Check this account's kind becomes a prompt.

### 6.2 Savings account

- Figures: Balance (note: Available, when the bank gives it), Rate (value with "APY", note "Since <date>", link Change opening today's rate form in a popup), Interest in <year> (note: link "By month" opening the chart, year picker and table in a popup).
- The rate check note shows only when it is a warning, as a prompt. "The rate is checked only on a synced account." and the other explanatory lines go.
- No tabs: a Transactions section heading, then the table. Interest deposits carry the Interest tag.

### 6.3 Loan

- Figures: Owed (note "of <borrowed> borrowed"), Next payment (note "Due <date>"), Rate (note "<term> months"), Paid off (month and year, note "<n> payments left", "Estimate" when estimated, or "Never at this payment"), Interest (to come, note "<paid> paid").
- Under the figures, one line: "Latest payment, <date>", a principal and interest bar, and the two amounts (escrow as a third part when present).
- Tabs: Transactions, Amounts due, Schedule, Pay faster or save. (Payments removed, owner 2026-12-22: see section 8.)
  - Amounts due: today's Amounts due list as a table, with Plan payment and Mark handled in the row menu, as on a card. A past amount that needs Mark handled also shows as a prompt.
  - Payments: today's linked payments (from paid-from accounts, with the Automatic tag) as a table.
  - Schedule: the whole-loan chart, then one table of every payment, past and to come: date, paid, principal, interest, escrow when any, extra, and Estimate where estimated. It absorbs today's Earlier payments list (Claude's call: the past payments are the first part of the schedule).
- Escrow: no section on the page. Editors set escrow from the menu item Escrow, shown only on a mortgage (6.11). Schedule shows an Escrow column only when amounts exist.

### 6.4 Credit card

- Figures: Owed, Next due (amount, note "Due <date>", or "Overdue since <date>" with the red "!"), Last payment (amount, note "<date>, from <account>", or "None yet"). Owner decision 2026-12-22: Last payment replaces Paid from, which stays in the details.
- Tabs: Transactions, Amounts due (today's list as a table, with Plan payment and Mark handled in the row menu), Promotions when the card has 0% promotions (each plan as rows).

### 6.5 0% promotion

- Figures: Owed, Ends (date), Pay each month (the plan's amount), Savings cover (when tracked).
- Tabs: Transactions, Amounts due, Payoff plan (Amounts due as on a loan).

### 6.6 Checking

- Figures: Balance, Available when given, Allocated on finance day when the account belongs to a panel.
- No tabs: a Transactions section and table.

### 6.7 Accounts

As the mockup: a header with "Bank sync: <time>, <n> of <m> left today", Sync now, and Add account; one table per kind (Cash, Credit cards, Loans, 0% promotions) with the kind's total in its heading row; each row has the account link, its note, and its balance. Hidden accounts and the Personal and Shared views keep today's behaviour, as controls in the header.

### 6.8 Overview

- Figures: Current balance, Allocated on finance day, Balance after allocation, Critical Debt, Long Term Debt (each a link to its section or screen).
- Prompts: suggestions waiting ("Review 3 suggestions"), 0% promotion warnings, Needs attention items.
- Below: tables for Cash, Critical Debt, Long Term Debt, and Allocated on finance day, in two columns at 1600px and up.

### 6.9 Finance day

- One tab per panel (the panel names), the first the default.
- In a panel: figures for the look-ahead's lowest point and the balance after this finance day; a prompt for balances to confirm (Review opens the Confirm and Adjust list); sections for Since the last finance day (a table) and Pay before the next finance day (a table); the look-ahead chart; Panel settings and Pay move into the panel's menu.

### 6.10 Other screens

Splits, a bill, groups, Add, History, Profile, Suggestions, Help, and the administrator screens move onto the surface with sections and tables, and lose explanatory sentences. No new layout is invented for them beyond sections, tables and popups. Help pages show prose at a readable width (about 72 characters).

### 6.11 Loan type (owner, 2026-12-20)

The owner asked that myFi tell loan types apart, so an auto loan gets no escrow and a mortgage does.

- A loan's details gain an optional `loanType`: `mortgage`, `auto`, `student`, `personal`, or `other` (the five types are Claude's call). It is the first field of the Details form, and the form requires it for a loan from now on.
- Only a mortgage shows the Escrow menu item. Escrow amounts saved on a loan of another type still count in the money math and still show in Schedule; nothing is hidden or deleted.
- The type replaces "Loan" in the kind note wherever it shows: "Mortgage -- Manual", "Auto loan -- Manual", "Student loan", "Personal loan", "Loan" for other or not set.
- Existing data: a forward migration sets `mortgage` on every loan that has escrow amounts; other loans stay unset until someone chooses.
- The API, the generated client, the MCP tool that saves details, and their tests carry the field (the project's MCP rule). The money math does not change.

### 6.12 Row details that sit inline today

Link lines with Undo and Unlink, the comment thread, the edit form, and expected-match notes open below their row, across the table's width, as they open below their row today. The row menu starts them.

## 7. Checking the work

- Each screen is checked as the owner sees it: a full-page screenshot at 1920x1080 in dark and light, then at 390x844. Look at the whole page: widths, empty space, alignment.
- Accessibility: tabs are links with `aria-current`; tables have header cells; the row menu button is named for its row ("Actions for Auto loan payment, Dec 5, 2026"); popups keep focus rules; colour contrast meets AA.
- Sections and tab panels keep `<section aria-labelledby>` regions, so end-to-end tests can still find them by name. Tests that click per-row buttons open the row menu first.
- The Content Security Policy fixture test keeps failing any inline style.

## 8. Changes to earlier designs

- First design, section 7: the colour table is replaced by 5.2; "Card surface" becomes the page surface; "Phone layout is designed and tested first" becomes desktop first, then iPhone (owner, 2026-12-20).
- `.claude/skills/ui-conventions/SKILL.md`: the Cards layout pattern is replaced by this system (surface, figures, prompt, tabs, tables, sections); its other rules stand.
- `web/src/lib/components/Card.svelte` is deleted once nothing uses it.
- Loans design, section 3: the lender's back-interest figure is removed. Lenders do not state it, so myFi always estimates it (owner, 2026-12-22).
- Loans design: a 0% promotion's payment may be $0, for lenders that take none until the end. A loan's payment stays above $0 (owner, 2026-12-22).
- No Payments tab on a loan, card or 0% promotion (owner, 2026-12-22). Payments linked to a manual account show in its Transactions as read-only rows: the paying transaction's description, a Payment tag (and Automatic), "From" the paying account, and the amount. Only payments in its balance show; one paired with a hand-entered payment on the account counts as that entry. A synced account's bank sends its own payment rows. The Last payment figure still reads the links.
- Loans design: payoff days start at 30 for a new promotion. A saved promotion keeps what it has (owner, 2026-12-22).
- Loans design, Pay faster or save (owner, 2026-12-22; layout Claude's call):
  - Extra each month has a slider in $5 steps, from $0 to 10 times the regular payment rounded up to $5 (at least $100; owner, 2026-12-22), beside the amount field. Moving it redraws the chart.
  - Savings account lists every savings account with a rate, then Custom rate. An account fills in its rate; a typed rate reads as Custom rate. A "?" says the account is used only for this comparison.
  - The two sides sit side by side with "vs" between them, both on the day paying faster ends the loan, each having spent the regular payment plus the extra every month (owner, 2026-12-22, option 1 of three: no guess at what anyone does after payoff). Each side's large figure is its savings less what it still owes that day; the higher one is outlined in the accent colour and says "$X more".
  - Pay faster lists Owed ($0.00), In savings (what its last, smaller payment leaves), Loan interest saved (whole loan) and Sooner by. Save instead lists Owed (the regular schedule's balance), In savings, Savings interest earned and Savings rate. What each side counts, and that taxes are not counted, sits in a "?" beside its heading. No sentences explain the results, and no Estimate tags show in the panel: the whole tab is an estimate.

## 9. Owner decisions

- 2026-12-20: approach 1 (section 4).
- 2026-12-20: loan types, so only a mortgage gets escrow (6.11).
- 2026-12-20: Claude redesigns the phone navigation (5.10).
- 2026-12-22: no Payments tab; linked payments show in Transactions (section 8).
- 2026-12-22: no lender's back-interest figure; a promotion's payment may be $0; payoff days default to 30 (section 8).
- 2026-12-23: a 0% promotion's Savings cover figure notes "<payoff date>, from <savings accounts>", as Last payment names its account, and has a "?" saying the savings are added together and taken by earlier payoffs first. The check pools every counted savings account, so no single account is short; the note names them all (Claude's call).
- 2026-12-22: Pay faster or save gets a $5 slider, Custom rate, "?" help, no result sentences or Estimate tags, and a vs layout that marks the side leaving more (section 8).

## 10. Left to the builder

- The order screens move in, after the shell, tokens, and the car loan.
- Component names and file layout, and whether tables share one component or one stylesheet.
- Exact figures and notes on kinds the owner has not seen (6.4 to 6.6), within 5.4.
- Which sentences go and which move to help pages, within 5.11.
- Light mode shades, within the roles and the AA rule.
