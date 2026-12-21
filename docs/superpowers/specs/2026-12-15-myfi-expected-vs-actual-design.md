# myFi phase 5 design: expected versus actual for personal spending

Date: 2026-12-15. Builds on `2026-12-11-myfi-design.md` (the first design), `2026-12-12-myfi-bank-sync-design.md` (phase 2), `2026-12-14-myfi-mcp-design.md` (phase 3) and `2026-12-15-myfi-budgeting-design.md` (phase 4). Everything in them still holds unless this document changes it. Section 9 lists the changes.

Marked **(Claude's call)** or **(builder's call)** where the owner did not decide. Everything else is an owner decision.

## 1. Intent

An expected transaction is a bill the person knows is coming, such as car insurance, $1,200, every August 2, from checking (phase 4). Today a synced charge that fits it is only suggested. Accepting the suggestion deletes the expected transaction, or moves a repeating one to its next date, and its amount is gone from the screens.

The owner treats the bank as the source of truth. A synced charge that fits an expected transaction should take its place at once, without a confirmation. The expected amount stays next to it for reference, and a real difference is brought to the person's attention on the finance day, the same way split bills handle expected versus actual (first design, section 5).

## 2. Goals, non-goals, anti-goals

**Goals**

- A synced charge links to its expected transaction on its own, and the person can undo the link.
- A linked charge shows the actual amount first, with the expected amount and the difference beside it.
- The finance day shows each match. A difference of more than 1% waits for the person to acknowledge it, then offers to change the expected amount of a repeating one.

**Non-goals**

- Matching charges to anything other than expected transactions. Split bills and card, loan and promotion payments keep phase 2's suggestions and their auto-confirm switches.
- Categories or reports on spending (dropped in phase 4).
- Splitting one charge across several expected transactions, or several charges into one.

**Anti-goals**

- An amount that changes without the person deciding. The expected amount of a repeating expected transaction changes only when the person says so.
- A match the person cannot see or undo.

## 3. Matching

- **Synced charges link on their own.** After each sync, a posted synced transaction that fits an expected transaction of the same account links to it at once. No confirmation and no switch.
- **Fits** keeps phase 2's rule: the same account, the same sign, at most 7 days from the expected date, and an amount within 20% of the expected amount (phase 2 ruling R49).
- **Money out only (Claude's call).** Automatic matching and everything in sections 5 and 6 cover money-out expected transactions, the bills this phase is about. A money-in expected transaction, such as a refund, keeps today's suggestion.
- **One candidate only (Claude's call).** The charge links on its own only when its only candidate of any kind is one expected transaction: no split bill, payment or transfer fits it too, and no other unlinked posted transaction in the account fits that expected transaction. Otherwise it stays a suggestion, as today. This follows phase 2's rule that two or more candidates never link by themselves, and keeps a charge meant for a split bill or a card payment from being taken silently.
- **When (Claude's call).** Matching runs after each sync, and when an expected transaction is added or changed: a posted synced charge already in the account that fits it, by the same rules, links then.
- **Hand-entered transactions (Claude's call).** A transaction typed into a manual account is not a bank record, so it keeps today's suggestion. Accepting the suggestion creates the same match as an automatic one, without the automatic mark.
- **Pending transactions** are never matched (phase 2).
- A match is marked automatic when myFi made it. History records myFi as the actor, as it does for sync.

## 4. The match

- A match keeps what the expected transaction was: its description, date and amount. Nothing about it is deleted.
- The linked charge shows its actual amount first, then "expected $1,200.00" and the difference ("$84.00 more" or "$12.00 less").
- **A one-off expected transaction** leaves the list of expected transactions; the match keeps its details.
- **A repeating expected transaction** moves to its next date with its current amount, as today.
- The charge is a bill, not spending (phase 4, step 2), as today.
- The look-ahead and the finance day use the charge's actual amount. The expected transaction for that date no longer counts.
- **Undo:** anyone with edit rights on the account can undo a match, automatic or not. The expected transaction comes back as it was: a one-off one returns, and a repeating one moves back to the matched date (builder's call on a repeat whose next date was changed in between). The charge returns to the suggestions, and it never links on its own again (phase 2).

## 5. Expected versus actual

- **Within 1%:** a charge whose amount is within 1% of the expected amount, either way, is paid as expected. 1% is 100 basis points of the expected amount, and exactly 1% counts as within. Example: expected $120.00, charged $120.43.
- **More than 1% off:** the match needs the person's acknowledgement.
- **Got it:** acknowledging the match. A person with edit rights on the account can do it; a person with view rights sees the match but has no button. It is one answer per match, not per person (Claude's call): one editor's Got it clears it for everyone who sees the account, as one person recording a bill's actual amount does for the group. The same holds for Change or Keep, which changes the shared expected transaction.
- **For a repeating expected transaction, one answer:** myFi asks for the amount of the later dates in place of Got it: "Next year's Car insurance:" with Expect $1,284.00 (the actual amount) and Keep $1,200.00. Either one records Got it too. The person decides; it never changes on its own. A one-off one has no amount to choose and asks for Got it alone (Claude's call). The owner chose one answer on 2026-12-21, because Got it followed by a second question was confusing. A match acknowledged before then still shows Expect and Keep until answered.
- **How the match shows:** Linked to (the expected transaction, on the account screen), Actual description (the bank's words), then Expected, Paid (Received for money in) and Difference as aligned figures. The difference reads "$84.00 more than expected" in the warning colour while it waits, or "Paid as expected" within 1%. Owner decisions, 2026-12-21: the screens say link, never match (Linked to, Undo link, and History's "linked the expected"), so one word names one thing.
- **Why it differs:** the person writes it as a comment on the charge. A match once had its own note; the owner removed it on 2026-12-21, because it duplicated Comments. Migration 12 copied each note into a comment by whoever last wrote it.
- Within 1% gives no offer to change the amount (Claude's call).

## 6. The finance-day screen

Step 3, "Pay before the next finance day", lists matches next to the amounts due, split bill shares and expected transactions it already lists.

- **Paid as expected:** a match within 1% whose expected date falls in the step's period shows as paid, with both amounts. No action.
- **Different:** a match more than 1% off shows with the difference, the automatic mark when myFi made it, its answer (Expect and Keep, or Got it) and Undo link. It stays in step 3 on every later finance day until someone acknowledges it, like an overdue amount (Claude's call).
- **After the answer:** it shows as answered, with no buttons but Undo link.
- An expected transaction nothing matched still shows as Overdue, and Mark handled still works (phase 4).

The account screen shows each match on its charge: both amounts, the difference, the automatic mark, and Undo link.

## 7. History and AI access

- History records each match (automatic or not), each undo, each Got it, and each change to a repeating expected amount, readable by everyone who can see the account (phase 2).
- Every new API operation gets an MCP tool or a reason in `excluded.go` (project rule). The finance-day tool shows matches and their state. Acknowledging a match and changing the expected amount are changes, so they need Allow changes (phase 3).

## 8. Help

- The help page and user guide on the finance day, and on expected transactions, describe automatic matching, Got it, the offer to change the amount, and Undo link. Change both together (project rule).

## 9. Changes to the earlier designs

- **Phase 2, section 5 (expected transactions):** "confirming removes the expected one" becomes: a synced charge links on its own and keeps the expected amount on the match (sections 3 and 4).
- **Phase 2, section 7:** automatic linking without a switch, for expected transactions only. Bills and payments keep their auto-confirm switches.
- **Phase 4, section 4 (expected expenses):** a match no longer only suggests; step 3 lists matches (section 6).
- **First design, section 8:** phase 5 is built as this design describes.

## 10. Left to the builder

- How a match is stored, and how existing matched transactions (`budget_bill`, `expected.matched` history) carry over. No install exists, so there is no data to migrate beyond what the migration needs to be valid.
- The API shape for undo, Got it, the note, and the amount offer, and which MCP tools cover them.
- Undo of a repeating match whose expected transaction was edited or matched again since.
- Which period of step 3 a match belongs to when its charge and its expected date fall in different periods.
- Whether the 1% rule and Got it also apply to a match accepted from a suggestion (a hand-entered transaction or an ambiguous charge). Claude's call: yes, a match is a match however it was made.
