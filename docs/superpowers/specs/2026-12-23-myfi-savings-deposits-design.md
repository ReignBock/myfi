# myFi design: savings deposits and promotion payoff accounts

Date: 2026-12-23. Builds on every earlier design, most of all `2026-12-15-myfi-budgeting-design.md` (phase 4, the finance day), `2026-12-15-myfi-loans-design.md` (phase 6, 0% promotions) and `2026-12-16-myfi-savings-design.md` (phase 7, savings). Everything in them still holds unless this document changes it. Section 10 lists the changes.

Items marked **(Claude's call)** or **(builder's call)** were not decided by the owner. Everything else is an owner decision.

**Status:** approved by the owner 2026-12-23.

**When:** built on its own branch after the page-system design review (branch `overview-actions`) merges. Not part of that review.

## 1. Intent

The owner pays off 0% promotions from savings before the back-interest hits. Today myFi adds every savings account together and checks that pool against all payoffs. The owner found that check hard to read, and it misses the real question: is the money going into a savings account each finance day, on top of what it holds now, enough to pay off the promotions that rely on it, each by its own Pay off by date?

This design ties each promotion to the one savings account that pays it off. It adds the **Savings deposit**: what goes into that account every finance day. The cover check then counts the balance today plus the deposits still to come. The finance day sets the deposit aside like a bill. When the deposit is too small, or the deposits actually made differ from the one set, myFi suggests a change.

## 2. Goals, non-goals, anti-goals

**Goals**

- Every 0% promotion, a promotion account or a promotion inside a card, has a **payoff account**: one savings account.
- Each savings account can have a **Savings deposit**: an amount moved into it on every finance day, from a named account.
- Savings cover on a promotion says whether its payoff account will hold enough on its Pay off by date, counting the balance now, the deposits before that date, and the promotions paid from the same account before it.
- The finance day sets each Savings deposit aside and lists it as a step to do, ticked off when the transfer is seen.
- myFi suggests raising a Savings deposit that will not cover its promotions, and correcting one that differs from the deposits actually made.

**Non-goals**

- Savings interest in the cover check. The check leaves it out, so it errs low (Claude's call).
- Moving money. myFi never moves money; the deposit is a plan and a reminder.
- Savings goals for anything other than 0% promotions.
- Pooling accounts. A promotion draws on one savings account, never several.

**Anti-goals**

- A "Covered" that depends on money set aside for something else. The whole balance of the payoff account counts (owner decision), so the owner keeps any emergency fund in another account. Help says so.
- A figure that reads as exact but is not. Predicted payoff amounts and predicted balances stay labeled (first design).
- Sentences on the screen that explain what the figures already show (page-system design).

## 3. Terms

| Term | Meaning |
| --- | --- |
| Savings deposit | The amount moved into a savings account on every finance day. Not "savings rate": that term already means a savings account's APY. |
| Payoff account | The savings account a 0% promotion is paid off from. |
| Pay off by | The promotion's payoff date: its end date less its payoff days, else its end date (phase 6). |
| Payoff amount | What the promotion is predicted to owe on Pay off by: the balance today less the minimum payments due before then (phase 6, unchanged). |

Add Savings deposit and Payoff account to the ui-conventions terms table.

## 4. Approaches

1. **A Savings deposit stored on the savings account (chosen, Claude's call).** One amount and one From account per savings account, repeating each finance day of the person who set it. The cover check, the finance day, the look-ahead and the suggestions all read it. It fits how finance days already work and keeps one number per account to suggest changes to.
2. **An expected transfer.** Reuse expected transactions (phase 5). They repeat monthly or yearly, not per finance day, and they have no "From" account in the panel sense, so finance-day repeats and transfer pairs would have to be added to them. Rejected: it bends a feature built for bills.
3. **A panel setting.** Put the deposit on the budget panel. A panel can hold several savings accounts, and a savings account's panel changes when its sharing changes, so the deposit would move or split. Rejected.

## 5. The payoff account

- Every promotion has one: a promotion account in its details, a promotion inside a card under Edit promotion.
- Only a US dollar savings account that is not hidden, and that the person setting it can see, may be chosen (Claude's call).
- **None chosen:** with exactly one such savings account visible, that account is used and shown, and nothing is stored (Claude's call). With two or more, the promotion gets a prompt, "Pick the savings account that pays this off", and Savings cover reads "Pick an account" until one is chosen. With none, Savings cover does not show.
- A viewer who cannot see the chosen payoff account sees no Savings cover figure for that promotion (Claude's call).
- Anyone with edit rights on the promotion can change it. The change is recorded in the account's history.

## 6. The Savings deposit

- Set on the savings account (its Settings, with edit rights): an amount in dollars and cents, and a From account (a checking account the person can see; default the panel's default paying account). Clearing the amount removes the deposit.
- **Whose finance days (Claude's call):** the deposit repeats on the finance days of the person who set it, and belongs to that person. It is a real transfer one person makes on their pay day, so every viewer gets the same dates and the same Savings cover answer. It shows as allocated, and as a finance-day step, only for that person. Another viewer of the shared savings account sees the deposit in the account's Settings and its effect on Savings cover, not on their own Overview or finance day. Someone else with edit rights who changes the deposit becomes its owner. If the owner has no finance days set, the deposit counts nothing and the account page says "Set your finance days to count this deposit" (the one sentence, since it names the fix).
- Changing it records who and when in the account's history.
- **What a period is:** from one of the owner's finance days up to the day before the next.
- **Matching (Claude's call):** money in to the savings account during a period counts toward that period's deposit: a transfer pair (phase 2) from any account, or money in that is not interest (phase 7's interest pick) and not a refund-like credit already linked elsewhere. Matches add up within the period. The step is Done when they reach the deposit amount; until then it reads "$50.00 of $200.00 left" and the rest stays allocated. Builder's call on any tolerance of days.
- **Ticking by hand:** the person can tick a period's step Done before the transfer posts. A tick is stored for that period. It closes the step and the allocation, and the cover check counts the unmatched rest as already in the account until the period ends or a match covers it (Claude's call: a tick means "I moved it", so cover must not dip while it is in transit).

## 7. Savings cover

For one payoff account, run in Pay off by order (ties by account name, then promotion name):

```
available = the payoff account's balance today (predicted if manual and unconfirmed)
for each promotion paid from it, in Pay off by order:
    available += what is still to come of the current period's deposit
                 (the deposit less what is matched; nothing once ticked or fully matched)
                 + Savings deposit × the owner's finance days after today, up to and including Pay off by,
                 counting each only once across the walk
    available -= amounts due and expected expenses paid from this account before Pay off by,
                 not counted yet
    if available ≥ payoff amount:  Covered;  available -= payoff amount
    else:                          Short by payoff amount − available;  available = 0
```

- A promotion whose payoff amount is not known takes nothing and is neither, as today.
- A result that rests on a predicted payoff amount or a predicted balance is predicted, as today.
- Money in cents, deposits counted as whole deposits, no interest (section 2).
- **Agreement with the look-ahead (Claude's call):** the walk also takes out amounts due and expected expenses paid from the payoff account (phase 4 B7), so Savings cover never says Covered while the look-ahead shows that account running out first. The current period's unmade deposit counts as still to come, matching the allocation (section 8).

**The figure** on a promotion (and each card promotion's section):

```
Savings cover (?)
Short $70.40
from Rainy Day Savings
```

- Value: Covered, Short $X, Unknown, or Pick an account. The note names the payoff account only. No date (owner decision).
- The "?" reads, with the account's figures filled in: "Rainy Day Savings has $1,200.00 now and gets $200.00 each finance day. By the Pay off by date it should hold enough to pay this off, after any promotions due before it." Without a deposit: "Rainy Day Savings has $1,200.00 now and no Savings deposit. By the Pay off by date it should hold enough to pay this off, after any promotions due before it."

**The savings account page** drops the pooled list (phase 7 section 6, item 2). In its place: the Savings deposit (amount, From account, or "None"), and the promotions it pays off, each with its Pay off by date, payoff amount, and Covered or Short.

## 8. The finance day

- **Allocated on finance day:** each Savings deposit not yet made for the current finance day counts as allocated, like an amount due. The Overview's "Allocated on finance day" rises by it and "Balance after allocation" falls by it (owner decision).
- **A step on the finance-day screen,** in the panel of the From account, after the amounts due (builder's call on the exact place):

  ```
  Savings deposits
  Move $200.00 to Rainy Day Savings    from Everyday    [Done]
  ```

  Done when matched (section 6) or ticked by hand.
- **The look-ahead:** each future finance day moves the deposit from the From account to the savings account. The combined line is unchanged when both are in the panel; the per-account view shows it. A promotion's payoff amount due is taken from its payoff account, not the card's paying account (changes phase 4 decision B7 for payoffs only; regular promotion payments still come from the paying account).

## 9. Suggestions

Suggestions are any recommendation the app makes, not only transaction links (owner decision). Two new kinds, listed with the others on the Suggestions screen and counted in "Review N suggestions".

- **Raise the deposit:** one per payoff account with any promotion short. It names the smallest Savings deposit, rounded up to $5, that covers every promotion paid from that account:

  ```
  needed = max over each promotion k (in order) of
           (payoff amounts and other money out of the account up to k
            − balance today − the current period's deposit still to come)
           ÷ the owner's finance days after today up to k's Pay off by
  ```

  "Raise the Rainy Day Savings deposit to $235.00 to cover 2 promotions." Accept sets the deposit. Dismiss hides it until the total short grows. A promotion with no finance day before its Pay off by cannot be helped by a deposit; it stays short and is left out of the amount (Claude's call).
- **Correct the deposit:** when the last 3 periods' matched totals are the same amount and differ from the Savings deposit set: "Your deposits to Rainy Day Savings look like $150.00 each finance day, not $200.00." With no deposit set, the same rule over money in during the last 3 periods of the person viewing the account: "Your deposits to Rainy Day Savings look like $150.00 each finance day." Accept sets it. Dismiss hides it until the detected amount changes (builder's call on "same amount": exact cents unless testing the demo data shows that is too strict).

These are recommendations. This changes the first design's anti-goal "the app never recommends a financial decision" for these two cases (owner decision).

## 10. Changes to earlier designs

- **Savings (phase 7) section 2:** future deposits now count in the cover check; pooling all savings ends. Section 5's check is replaced by section 7 here. The Overview shortfall warning stays: one Needs attention item while any promotion is short, linking to the raise suggestion when there is one, else to the payoff account. Its dismissal rule is unchanged.
- **Savings (phase 7) section 6:** the savings page's coverage list is replaced (section 7 here).
- **Loans (phase 6):** every promotion gains a payoff account. The 30-day payoff warning's savings sentence reads from the new check: "Rainy Day Savings covers it." or "Rainy Day Savings is $70.40 short of it."
- **Budgeting (phase 4) decision B7:** a promotion's payoff amount due is paid from its payoff account in the look-ahead.
- **Budgeting (phase 4) section 2, "no money set aside in buckets":** a Savings deposit is a planned transfer on finance day, not a bucket; the rest holds.
- **First design, anti-goal "no advice":** section 9's two suggestions.
- **Page system, 2026-12-23 Savings cover note:** the "<date>, from <all savings>" note and its pooled "?" (commit fc503a3) are replaced by section 7.
- **API and MCP:** new and changed operations follow the project rules (OpenAPI first; each operation gets an MCP tool or a reason in `excluded.go`). The coverage response becomes per payoff account. Setting a deposit or a payoff account needs Allow changes for the AI.

## 11. Left to the builder

- Storage: where the deposit, its From account, its setter, and each promotion's payoff account live; migrations are forward-only.
- The matching window and tolerance (section 6) and the equal-amount rule (section 9), within the rules stated.
- The exact place of the Savings deposits step on the finance-day screen.
- Help pages and `docs/user` cover the deposit, the payoff account, the cover check and both suggestions, with the same words in both.
