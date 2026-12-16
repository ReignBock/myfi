<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Loans">
	<p>
		A loan account shows what you owe, when it ends, how each payment splits, and the interest.
		Estimates are marked Estimate.
	</p>
	<h2>Set up a loan</h2>
	<ol>
		<li>Open the account and find Details.</li>
		<li>Tap Edit details.</li>
		<li>
			Enter the Interest rate and the Payment. The payment is the full amount on your statement,
			escrow included.
		</li>
		<li>Choose Loan ends by, then enter the Term in months or the Payoff date.</li>
		<li>
			Enter the Original amount and the First payment date. With both, the chart and Interest paid
			cover the whole loan, including the months before myFi saw it.
		</li>
		<li>Tap Save details.</li>
	</ol>

	<h2>Read the Loan section</h2>
	<p>The Loan section shows:</p>
	<ul>
		<li>What you owe. It says Predicted when the balance is a prediction.</li>
		<li>
			When the loan is paid off, worked out from the balance, the rate and the payment. It says
			Estimate. If the loan is more than a month ahead of or behind the term in Details, the section
			also shows the date the details say.
		</li>
		<li>
			Latest payment: a bar split into principal, interest and escrow, with an amount for each.
		</li>
		<li>
			Earlier payments: a thinner bar for each, newest first. Tap Show all to see more than the
			latest 12.
		</li>
	</ul>
	<p>
		A payment above the usual amount shows how much extra went to principal. A split marked Estimate
		is worked out from the rate, because myFi has no balance for that payment.
	</p>

	<h2>Add escrow</h2>
	<p>
		Escrow is the part of each payment that does not lower the loan. A loan without escrow shows
		none.
	</p>
	<ol>
		<li>Open the loan and find Escrow.</li>
		<li>In From payment date, pick the first payment the amount applies to.</li>
		<li>In Escrow each payment, enter the escrow from your statement.</li>
		<li>Tap Save escrow.</li>
	</ol>
	<p>
		When the escrow changes, add the new amount with its date. The earlier amounts stay. To replace
		an amount, save a new one with the same date. To delete an amount, tap Remove next to it.
	</p>

	<h2>Check the interest</h2>
	<p>
		Find Interest. Paid so far is the interest in the payments, with the number of payments. Still
		to come is the interest from today to the payoff, marked Estimate.
	</p>
	<p>
		If Interest says it counts only the payments myFi has, add the Original amount and First payment
		date in Details.
	</p>

	<h2>Pay faster or save?</h2>
	<ol>
		<li>Find Pay faster or save?</li>
		<li>In Extra each month, enter an amount.</li>
		<li>
			Savings rate (APY) starts with the rate of your savings account. With two or more savings
			accounts, pick one in Savings account. Change the rate if you like, or enter one if you have
			no savings account with a rate.
		</li>
		<li>Read the two sides.</li>
	</ol>
	<p>
		Pay faster shows the interest you save, and how much sooner the loan ends. Save instead shows
		saving the same amount each month, plus what the smaller last regular payment leaves over. Both
		sides show the money in savings on the date the loan ends at its regular payment, and the line
		below them says which side leaves more. Both are estimates. Taxes are not counted.
	</p>
	<p>
		If you enter only the extra amount, the chart shows the shorter loan, and the comparison waits
		for a rate. Nothing you type is saved.
	</p>

	<h2>Read the whole-loan chart</h2>
	<p>
		Find Whole loan. Each thin bar is one payment, from the first to the last. Principal is at the
		bottom, then interest, then escrow.
	</p>
	<ol>
		<li>Point at a bar, or tap it, to read its month and split.</li>
		<li>Find the line for today. Bars after it are lighter and are estimates.</li>
		<li>Tap Show as table to read every payment as a row. Tap Hide table to close it.</li>
	</ol>
	<p>
		With an extra amount in Pay faster or save?, the chart shows the loan with that extra amount.
	</p>
</HelpTopic>
