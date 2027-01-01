<!-- Written by web/help.mjs from docs/user/src/accounts/manual.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Manual accounts and predictions">
	<p>Add a manual account when SimpleFIN Bridge cannot reach it.</p>

	<h2>Add a manual account</h2>
	<ol>
		<li>Open Overview and tap Add a manual account.</li>
		<li>Enter a Name and choose the Kind.</li>
		<li>Enter the Starting balance.</li>
		<li>
			In Balance is, choose Owed or A credit for a card, loan, or 0% promotion. Choose In the
			account or Overdrawn for checking or savings.
		</li>
		<li>In Balance at the end of, enter the day the balance is from. It starts as yesterday.</li>
		<li>Tap Add account.</li>
	</ol>
	<p>
		The starting balance includes its own day. An entry dated that day does not change it. Date
		entries from the next day on.
	</p>
	<p>
		The account's Transactions list ends with Account added to myFi, dated with the Starting
		balance's day and showing its amount, so the balance always shows where it starts.
	</p>

	<h2>Add details to a card, loan, or 0% promotion</h2>
	<ol>
		<li>
			Open the account and tap Add details. Once the account has details, tap the menu button at the
			top right, then Details and Edit details.
		</li>
		<li>Enter the Due day and the other fields for its kind.</li>
		<li>For a card, choose How you pay it. See below.</li>
		<li>In Paid from, choose the checking or savings account you pay it from.</li>
		<li>Tap Save details.</li>
	</ol>
	<p>A change of the details starts with the next due date. Past due dates stay as they were.</p>
	<p>
		Amounts due and predictions need these details. Synced cards and loans need them too. The
		finance day look-ahead takes the payments out of the Paid from account.
	</p>
	<p>How you pay it decides what the finance day lists for a card:</p>
	<ul>
		<li>
			In full by the due date: what the card owes, once a month, on the finance day before its due
			date.
		</li>
		<li>
			In full every finance day: what the card owes, on every finance day. 0% promotions stay on the
			due date.
		</li>
		<li>A set amount each month: that amount for each due date. The rest stays card debt.</li>
	</ul>

	<h2>Promotions inside a card</h2>
	<p>
		A card can carry 0% promotional balances inside it. Add the purchase with +, then mark it with
		the gift button in Transactions.
	</p>
	<p>
		myFi predicts each promotion's remaining balance after each due date. See <a
			href={resolve('/(app)/help/promotions')}
		>
			0% promotions
		</a> for the payoff plan.
	</p>

	<h2>Add a transaction</h2>
	<ol>
		<li>Open the account and tap + at the top right.</li>
		<li>Enter the Description and the Amount.</li>
		<li>Choose Deposit or Withdraw, and the Date.</li>
		<li>Leave Repeat on Never.</li>
		<li>Tap Add transaction.</li>
	</ol>
	<p>
		The transaction shows in Transactions, marked Added manually. With a date after today, or a
		Repeat, a deposit is added as expected, and a withdrawal is added as a bill.
	</p>
	<p>
		On a card, loan, or 0% promotion that owes money, tap Fill in the amount owed to enter a payment
		of the whole balance. Check it, then tap Add transaction.
	</p>
	<p>
		To record both sides of a move between two accounts, choose the other account in To account, or
		in From account for a deposit. myFi adds the opposite amount there on the same day and links the
		two as a transfer. Money into a card, loan, or 0% promotion is also linked as a payment.
	</p>
	<ul>
		<li>
			On a synced checking or savings account, the other side shows as expected until the bank
			reports it. myFi then puts the bank's transaction in its place and links the two, so the money
			counts once.
		</li>
		<li>
			A bank transaction of another amount is not linked by itself. It is the first suggestion.
			Accept it, and the transaction you added gets the bank's amount.
		</li>
		<li>A withdrawal to a synced card, loan, or 0% promotion is linked as a payment.</li>
		<li>A transaction with a date after today, or a Repeat, has no other account.</li>
	</ul>
	<p>
		To change a linked transaction, tap Unlink first. Each side is then changed or deleted on its
		own.
	</p>
	<p>To change an unlinked one, tap Edit. To remove it, tap Delete and confirm.</p>

	<h2>Predictions</h2>
	<p>A manual card, loan, or 0% promotion gets a predicted balance after each due date.</p>
	<p>
		myFi starts from the last confirmed balance. It adds charges, takes away payments, and adds
		estimated interest.
	</p>
	<p>
		The interest estimate is one month of the yearly rate on the amount still owed after the
		payment, rounded to the nearest cent.
	</p>
	<p>A 0% promotion has no interest before its end date.</p>
	<p>Every predicted value shows Estimate until you confirm it.</p>
	<p>
		Manual checking and savings accounts have no predictions. Their transactions set the balance.
	</p>

	<h2>Confirm or adjust a prediction</h2>
	<p>Open the account. When predictions wait, a line says how many. Tap Review next to it.</p>
	<ul>
		<li>If the lender shows the same balance, tap Confirm.</li>
		<li>If it differs, tap Adjust. Enter the Amount, choose Owed or A credit, and tap Save.</li>
	</ul>
	<p>The value becomes the confirmed balance. The next prediction starts from it.</p>
	<p>A confirmed balance includes its own day. An entry dated that day does not change it.</p>

	<h2>Expected transactions</h2>
	<p>
		Add a deposit you expect in the future, on any account you can edit. Money you will pay is a
		bill. See <a href={resolve('/(app)/help/bills')}>Bills</a>.
	</p>
	<ol>
		<li>Open the account and tap + at the top right.</li>
		<li>Enter the Description and the Amount.</li>
		<li>Choose Deposit and the Date.</li>
		<li>In Repeat, choose Never, Every month, or Every year.</li>
		<li>Tap Add expected transaction. With Withdraw, the button reads Add bill.</li>
	</ol>
	<p>
		It shows in Transactions, marked Expected, with its date and how it repeats. It changes no total
		or amount due. The finance day look-ahead counts it on its date.
	</p>
	<p>
		A monthly one on the 29th, 30th, or 31st falls on the last day of a shorter month. A yearly one
		on February 29 falls on February 28 in other years.
	</p>
	<p>To change it, tap Edit. To remove it, tap Delete and confirm.</p>

	<h2>Paid another way</h2>
	<p>
		If an expected transaction happened without one myFi can link, for example in cash, open it and
		tap Paid another way. If its date is still to come, myFi asks first, because this cannot be
		undone.
	</p>
	<ul>
		<li>Never: it leaves the list.</li>
		<li>Every month or Every year: it moves to its next date.</li>
	</ul>

	<h2>History</h2>
	<p>
		Open the account, tap the menu button at the top right, then Account History. It lists each
		change to the account, newest first.
	</p>
	<p>
		It also lists auto-confirm switches, comments, and rejected suggestions. A change made through
		an AI app shows the person's name with an AI tag.
	</p>
</HelpTopic>
