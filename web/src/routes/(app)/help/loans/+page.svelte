<!-- Written by web/help.mjs from docs/user/src/accounts/loans.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Loans">
	<p>
		A loan account shows what you owe, the next payment, the rate, when the loan is paid off, and
		the interest to come. Estimates are marked Estimate.
	</p>

	<h2>Set up a loan</h2>
	<ol>
		<li>
			Open the account and tap Add details. Or open the menu and tap Details, then Edit details.
		</li>
		<li>In Type, choose Mortgage, Auto, Student, Personal or Other. Only a mortgage has escrow.</li>
		<li>
			Enter the Interest rate and the Payment. The payment is the full amount on your statement,
			escrow included.
		</li>
		<li>Choose Loan ends by, then enter the Term or the Payoff date.</li>
		<li>
			Enter the Original amount and the First payment date. With both, the schedule and the interest
			paid cover the whole loan, including the months before myFi saw it.
		</li>
		<li>Tap Save details.</li>
	</ol>

	<h2>Read the figures</h2>
	<p>The top of a loan shows:</p>
	<ul>
		<li>Owed, with the amount borrowed. It says Estimate when the balance is a prediction.</li>
		<li>Next payment, with its due date.</li>
		<li>Rate, with the term.</li>
		<li>
			Paid off: the month the loan ends, worked out from the balance, the rate and the payment, with
			the payments left. It says Estimate. If the payment never covers the interest, it says Never.
		</li>
		<li>Interest: the interest still to come, with the interest paid so far.</li>
	</ul>
	<p>
		Under the figures, Latest payment shows a bar split into principal, interest and escrow, with an
		amount for each.
	</p>

	<h2>Add escrow</h2>
	<p>
		Escrow is the part of each payment that does not lower the loan. Only a mortgage has escrow.
	</p>
	<ol>
		<li>Open the mortgage, open the menu and tap Escrow.</li>
		<li>In From payment date, pick the first payment the amount applies to.</li>
		<li>In Escrow each payment, enter the escrow from your statement.</li>
		<li>Tap Save escrow.</li>
	</ol>
	<p>
		When the escrow changes, add the new amount with its date. The earlier amounts stay. To replace
		an amount, save a new one with the same date. To delete an amount, tap Remove next to it.
	</p>

	<h2>Read the schedule</h2>
	<ol>
		<li>Tap Schedule.</li>
		<li>
			Point at a bar in the chart, or tap it, to read its month and split. Bars after the line for
			today are lighter and are estimates.
		</li>
		<li>
			Read the table under the chart: every payment, past and to come, with its principal, interest,
			escrow and extra.
		</li>
	</ol>
	<p>
		A split marked Estimate is worked out from the rate, because myFi has no balance for that
		payment.
	</p>

	<h2>Pay faster or save</h2>
	<ol>
		<li>Tap Pay faster or save.</li>
		<li>Move the Extra each month slider, in $5 steps, or type an amount.</li>
		<li>
			Savings rate (APY) starts with the rate of your largest savings account. Pick another account
			in Savings account to use its rate, or pick Custom rate and type one. The account is used only
			for this comparison: no money moves.
		</li>
		<li>Read the two sides.</li>
	</ol>
	<p>
		Both sides stop on the day paying faster pays off the loan, and each has spent the regular
		payment plus the extra every month. Pay faster owes nothing and keeps what its last, smaller
		payment leaves over. Save instead has paid the regular payment, saved the extra at the savings
		rate, and still owes the rest of the loan. Each side shows its savings less what it owes; the
		higher one is outlined and says by how much. Taxes are not counted.
	</p>
	<p>The chart under them shows the loan with the extra amount. Nothing you type is saved.</p>

	<h2>Amounts due and payments</h2>
	<p>
		Tap Amounts due to see each payment due. If you paid a past one without a payment myFi can link,
		tap the row's menu, then Paid another way. Payments linked from your other accounts show in
		Transactions.
	</p>
	<p>
		The payment is also a bill on Bills. To share it with a group, see <a
			href={resolve('/(app)/help/splitting')}
		>
			Split bills
		</a>.
	</p>
</HelpTopic>
