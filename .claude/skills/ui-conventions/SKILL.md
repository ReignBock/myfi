---
name: ui-conventions
description: Use when changing or adding anything a person sees in myFi's pages, help pages, or user guide - wording, labels, the small notes under names, cards, menus, popups, the sidebar, or page layout. Gives the owner's terms, the copy rules, the layout patterns already in use, and how to check a change in the running app.
---

# UI conventions

The owner set these during the design review of the running app (December 2026). Follow them for new screens too. When the owner gives wording, use it exactly, punctuation and capital letters included. Do not swap in a "cleaner" form without asking.

## Principles

- One clear next action per screen. The important number comes first.
- Keep text minimal. No sentence that explains what the screen already shows. A card is its title, its figures, and its controls.
- Nothing has to be remembered between screens. Show amounts and dates where the decision is made.
- Short pages over long ones. Rarely used controls go in a menu, not a card.
- A control that does nothing in the current state is hidden, not shown disabled (for example Personal and Shared until something is shared). The exception is a count that reaches zero: "Review 0 suggestions" stays, greyed out.

## Terms

One term, one meaning, everywhere: pages, help pages, `docs/user`, API descriptions, and MCP tool text.

| Use | Not | Meaning |
| --- | --- | --- |
| Manual | kept by hand, by hand | An account myFi does not sync. |
| Synced | | An account from SimpleFIN Bridge. |
| Added manually | entered by hand | A transaction someone typed. |
| Deposit, Withdraw | Money in, Money out | A typed transaction's Direction, in that order. Withdraw is the default. |
| Never | Once | Repeat for a transaction that does not repeat. The default. |
| Personal, Shared | Mine, Ours | Overview and Accounts views: only your accounts, or yours plus those shared with you. |
| Critical Debt | | Credit cards, plus 0% promotions ending within 3 months. |
| Long Term Debt | | Loans (mortgages are loans), plus 0% promotions ending later. |
| Estimate | Predicted | The tag on a value that rests on a prediction or an estimate, until confirmed. The feature itself is still a prediction ("predicted balances to confirm"). |
| Current balance | Cash right now | Checking and savings total. |
| Allocated on finance day | Due by finance day | What belongs to the current finance day. |
| Balance after allocation | Left after those | Current balance less what is allocated and unpaid. |
| Bank sync | SimpleFIN Bank Sync | The status in Accounts' header (owner, 2026-12-21): a dot (green within a day of the last sync, amber when older, never synced, or disconnected) with "Synced 12 min ago" (the exact time on hover), then Sync now with the runs left as a count, or "Next at <time>" while it waits. Without a connection the header has Connect bank (to Profile). |
| Account Settings, Account History, Rate History | Settings, History, Rate history | Items in an account's menu. Rate History shows on savings accounts only. |

The Finance day panel still says "Mine": renaming it is an open question for the owner.

## Copy rules

- No em-dashes and no emoji. Short sentences, active voice.
- A note under a name joins its parts with ` -- `: "Dec 2, 2026 -- Added manually".
- **Account screen header** (owner, 2026-12-21): one line under the name. A synced account starts with the sync status (`SyncStatus`: dot, "Synced 12 min ago", exact time on hover), then the tags (`accountHeaderTags`: kind, the bank or Manual, "Shared by Casey, view only", another currency, Hidden). The bank tag (rose) reads "Example Bank", plus the bank's own name for the account only when it was renamed in myFi (`bankLine`). No Synced tag there: the status says it. `Page` takes these through its `meta` snippet.
- **Tags** (`Tags.svelte`, `accountTags`, `accountHeaderTags`): an account's facts are small coloured bubbles, never grey (owner, 2026-12-21), one colour per kind of fact: the account kind (green), the bank on the account screen (rose), Synced (blue), Manual (teal), "Shared by <name>" (violet), "<currency>, not in totals" (orange), Hidden (cyan outline), and Estimate (amber, just left of a predicted amount). Each colour passes 4.5:1 on its bubble (`tokens.test.ts`).
- Section and table titles in Title Case only where the owner wrote them that way ("Critical Debt", "Long Term Debt", "Account Settings"). Otherwise sentence case.
- An owed balance is a negative amount, "-$1,284.10", and a credit a positive one, "$12" (owner, 2026-12-21; see `money-rules`). Debt totals on Overview are negative too.

## Layout patterns

The page system (design `docs/superpowers/specs/2026-12-20-myfi-page-system-design.md`) replaces cards. There is no Card component; `web/src/lib/noCard.test.ts` keeps it out.

- **Page** (`Page.svelte`): one surface per screen on the darker edge, centered, at most 1280px (`narrow`: 560px, for a short message). Its header holds the h1 title, one muted note line under it, and the screen's actions on the right (buttons, the menu button). On a phone the surface fills the screen.
- **Key figures** (`Figures`, `Figure`): the screen's important numbers first, in one bordered row with dividers. A figure is a label, a value with cents, an optional tag (Estimate, Expected), an optional note, and an optional link or action.
- **Prompt** (`Prompt.svelte`): one thing that needs the person, with its button(s), after the figures. A count at zero stays as a quiet prompt with its button greyed.
- **Tabs** (`PageTabs`): a screen with several views has tabs that set `?tab=`; the first has none. Back returns to the previous tab. A single tab is not shown.
- **Tables** (`table.data`): any list of similar rows. Names in the text colour (underlined on hover), a small note after the name joined with ` -- `, amounts right-aligned with tabular figures. A row with several actions has one "..." `RowMenu`, named "Actions for <row>". What opens from a row (a form, comments, links) sits in a full-width row below it. A row with one obvious action may keep a visible button.
- **Transaction rows** (`TransactionList`) are one line: date, name and tag, amount, and an arrow button on the right named "Details for <name>, <date>". A click anywhere on the line opens it; the open row and what shows under it share the `surface2` shade. Open, it shows in order: suggestions (Reject, Accept), the match, facts (Actual description, Status, Link), any form, the actions as buttons (group "Actions", hidden while a form is open, one shared "Needs a connection" note offline), then comments. No "..." menu on transaction rows.
- A matched charge shows its expected transaction's name. Open, `MatchRow` lists Linked to (with a quiet Undo link beside it), Actual description, Expected, Paid and Difference as aligned figures, then one answer: Expect or Keep for a repeating expected transaction, Got it for a one-off one.
- Every tag says what it means on hover, keyboard focus or tap: wrap it in `TagTip` (the `Tags` bubbles do it by tone), and put general words in `web/src/lib/tagHelp.ts`. A new tag word needs its entry there. The tag keeps its look; the tip is its description. In e2e tests, read a tag's text with `useInnerText: true`, since the hidden tip is part of its text content.
- A transaction's own line carries the tags about it, after its name: Pending or Interest, then tags for what it is linked as (Bill, Payment, Transfer, or Planned for a charge linked to an expected transaction; `kindTag`, `linkTags` in `account.ts`, tips from `linkHelp`), then Automatic. Transaction tags are coloured pills like the account tags, one colour per word (`.tag.<word>` in `TransactionList`): Expected orange, Pending orange-red, Interest green, Bill purple, Payment blue, Transfer pink, Planned teal, Automatic cyan. Expected is only the tag of an expected transaction itself (not happened yet), shown before its amount. The open row's "Linked to" line shows only the name, with Undo link or Unlink as a quiet button.
- An expected transaction's row is dimmed (muted text), since it has not happened yet. Its Expected tag sits before the amount. Its tip says the balance does not include it.
- A minor action that reverses what a line shows sits on that line as a `quiet` Button (text only, accent, underlined), not among the row's actions.
- A red "!" (`--needs`, an img named "Needs your answer") before the amount marks a row waiting on the person: a suggestion, or a match more than 1% off or with an offer (`needsAction` in `web/src/lib/account.ts`). Only for people with edit rights.
- **Sections** (`Section.svelte`): a part of a page that is not a table: an h2 and its content, with a divider before the next. No boxes.
- **Wide screens:** Overview's tables and Profile's sections go to two columns at 1600px and up. Help prose stops at 72 characters.
- **Account screen header:** the name and its note on the left; on the right, a `+` button, then a menu button (three lines).
  - `+` opens "Add a transaction" on a manual account or "Add an expected transaction" on a synced one. On a manual account one form does both: a date after today, or a Repeat other than Never, adds an expected transaction (`entryTarget` in `web/src/lib/account.ts`). Saving closes the popup.
  - The menu lists Account Settings (edit rights), Account History (everyone), on a savings account Rate History (everyone; correcting a rate needs edit rights), Details on a card, loan or 0% promotion, and Escrow on a mortgage. Account Settings holds the name, Hide, Remove, Sharing, auto-confirm, and Stop tracking interest.
- **Other screen menus:** Finance day's menu button opens Panel settings, Pay and History for the open panel; Splits' opens Group settings.
- **Popups and menus** are one native `<dialog>` opened with `showModal()`. The page is shaded behind it (`::backdrop`). Escape or a click on the shade closes it (the click lands on the dialog element itself). It drops down from under the button that opened it, right edges lined up. On a phone (under 768px) it is the screen width less 16px a side, with 8px inner padding. Its width also stops at the room left of that button, so it never runs off the screen. Every popup has an X (`CloseButton`) at its top right that closes it like Escape, as a way out on any screen. The X comes last in the markup, so the popup's first control still gets the focus. A menu (owner, 2026-12-21) takes a `heading`, what it is about (the account's name, the row, the group, the person's name for the top bar menu, the panel's title): it sits on the X's line in small grey type, with a divider under it, and the choices are one list of full-width rows (44px tall, no boxes) lit on hover and keyboard focus. A popup with a form or a history starts with its `popup-title` h2 on the X's line (owner, 2026-12-21). Set its position through the element's `style` object in script, never a `style` attribute: the Content Security Policy blocks inline styles.
- **Help tips** (owner, 2026-12-21): a "?" (`HelpTip`) beside a control the owner names says what it does. A mouse hover or keyboard focus shows it; a click or tap keeps it open until a click elsewhere or Escape, which closes only the tip. The sentence says the effect for this row, and its parts from the data (names, amounts, dates) show in the accent colour (`HelpPart.value`). In a row menu, an item's `help` puts the "?" at the end of its row. First one: Undo link (`undoLinkHelp`).
- **Asking once:** an offer that follows an action (for example "Track similar transactions as interest?" after the first Mark as interest) uses `ConfirmDialog` and is asked at most once per visit.
- **Sidebar:** a link with sub-links (Overview with All Suggestions, Accounts with each shown account, Splits with each group when there are two or more) has an arrow button. Groups and New group live on Profile, not in the sidebar (owner, 2026-12-21); New group is a secondary button there. Sub-links are hidden until it is opened, and open on their own when one of them is the current page. Sub-links sit past a 2px guide line, indented further, in smaller type. A long name ends in an ellipsis. The current page shows a raised row with a 3px accent edge, not a solid accent block. The Groups heading has a divider above it and small capitals.
- **Phone navigation:** a top bar with "myFi" and the person's initial, which opens Profile, History and Help. A bottom bar with Overview, Accounts, Add (the round accent button in the middle, opening Add a bill), Finance day and Splits, each an icon over its label. Overview carries the waiting suggestions count.

## Checking a change in the running app

- Judge design from full-page screenshots at 1920x1080 (Playwright against `just dev`, signed in through the fake OIDC provider). Look at the whole page: widths, empty space, alignment, not only the changed part.
- Restart `just dev` after a server, API, migration, or `web/e2e/simplefin-seed.json` change.
- Vite's file watcher can stop picking up changes. Before saying a change is live, check what the dev server serves: `curl -s http://127.0.0.1:5173/src/lib/<file>.ts | grep <new text>`. If it is stale, restart `just dev`.
- Check every change at desktop first (1920x1080), then at iPhone size (390x844).
