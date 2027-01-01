<!-- Written by web/help.mjs from docs/user/src/bills/splitting.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Split bills">
	<p>
		A split divides a bill between the people in a group. Splits adds up each month and says who
		pays whom. See <a href={resolve('/(app)/help/settling')}>Settle a month</a>.
	</p>

	<h2>Split a bill</h2>
	<ol>
		<li>Open the bill and tap Split this bill.</li>
		<li>Choose the Bill type, and who it is Paid by.</li>
		<li>In First due date to split, choose where the split starts.</li>
		<li>To use other percentages than the bill type's, check Edit split for this bill.</li>
		<li>Tap Save.</li>
	</ol>
	<p>
		Each due date from then on counts in its month on Splits. If that month is settled, it counts in
		the next one that is not.
	</p>
	<p>
		To change the split of the due dates to come, tap Edit under Split. To change one due date, tap
		it under Payments, then Edit or Edit split.
	</p>

	<h2>End a split</h2>
	<ol>
		<li>Open the bill. Under Split, tap End split.</li>
		<li>Tap End split again to confirm.</li>
	</ol>
	<p>
		What is paid stays on Splits. The group no longer shares what is unpaid. The bill goes on for
		the person who added it.
	</p>

	<h2>Split one transaction</h2>
	<p>Split a transaction on its own when it pays no bill, such as a dinner.</p>
	<ol>
		<li>Open the account. On the transaction's row, tap Split this transaction.</li>
		<li>Check the Name, the Bill type, and who it is Paid by. Tap Save.</li>
	</ol>
	<p>
		The button shows on money out that is posted and not linked. You and the account's owner must be
		in the same group.
	</p>
	<p>
		To change the split, open the transaction and tap Edit split. To undo it, tap Remove there. The
		others in the group find it on Splits.
	</p>
	<p>
		If the transaction pays a bill, split the bill. Open the transaction and tap Split this bill.
	</p>
	<p>A card's payment cannot be split. Split the purchases on the card.</p>

	<h2>Split a loan payment</h2>
	<p>
		You can split the payment of a loan or a 0% promotion you own. Open its bill on Bills and tap
		Split this bill.
	</p>
	<p>What you pay on top of the amount due, such as extra principal, is not shared.</p>
	<p>When the loan is almost paid off, compare its last months on Splits with the bank.</p>

	<h2>This is a loan payment</h2>
	<p>
		Use this when you added a bill for a loan, and the loan is also an account in myFi. The two then
		become one.
	</p>
	<ol>
		<li>Open the bill, tap the menu button at the top right, then This is a loan payment.</li>
		<li>Choose the Account and tap Continue.</li>
		<li>Tap Use the account.</li>
	</ol>
	<p>
		The bill you added stops. Its split goes on with the account, from the oldest unpaid due date. A
		month you paid on the bill you added shows Paid another way on the account. If a group already
		splits the account, it shares that month as paid. It has no Undo while the bill you added has
		that month. Once you delete that bill or that due date, Undo makes the month due on the account.
	</p>

	<h2>What the group sees</h2>
	<ul>
		<li>
			The bill's name, due dates, amounts, comments, and split, from the first due date it shares.
		</li>
		<li>Each linked payment: its date, amount, description, and account name.</li>
	</ul>
	<p>The group sees nothing else of the account. It never sees a loan's balance or rate.</p>
	<p>
		Everyone in the group can change a split bill. On a loan or 0% promotion they can change the
		split only.
	</p>

	<h2>Bill types</h2>
	<p>
		Every split has a bill type, such as Mortgage or Repairs. It sets a percentage for each person
		in the group. The percentages add up to 100.
	</p>
	<ol>
		<li>On Splits, tap the menu button at the top right, then Group settings.</li>
		<li>Under Bill types, add a type or change one.</li>
	</ol>
	<p>
		A change counts for due dates that are not on Splits yet. What is on Splits keeps its
		percentages.
	</p>
	<p>To stop using a bill type, tap Archive next to it. New splits cannot use it.</p>

	<h2>Cents that do not divide evenly</h2>
	<p>
		Each person gets their share rounded down to a cent. Each cent left over goes to a different
		person, the share closest to rounding up first. The same bill always splits the same way.
	</p>
	<ul>
		<li>
			Jordan and Casey split $10.01 50/50. The shares tie at $5.005. One of them gets $5.01 and the
			other $5.00, the same way every time.
		</li>
		<li>
			Jordan, Casey, and Riley split $1.00 33.33%, 33.33%, and 33.34%. Each gets 33 cents, and 1
			cent is left. Riley is closest to rounding up and pays 34 cents.
		</li>
	</ul>
</HelpTopic>
