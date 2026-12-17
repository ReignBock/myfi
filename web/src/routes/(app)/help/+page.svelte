<script lang="ts">
	import { resolve } from '$app/paths';
	import Card from '#lib/components/Card.svelte';
</script>

<svelte:head><title>Help - myFi</title></svelte:head>

<h1>Help</h1>
<Card>
	<ul>
		<li>
			<a href={resolve('/(app)/help/install')}>Add myFi to your home screen</a>
			<span>Open myFi from an icon, full screen.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/dates')}>Dates and times</a>
			<span>Choose how dates and times show on every screen.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/bills')}>Add and change bills</a>
			<span>Add, edit, and delete bills, and see who changed what.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/splitting')}>How bills are split</a>
			<span>Bill types, percentages, and cents that do not divide evenly.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/expected')}>Recurring bills and expected amounts</a>
			<span>Expected and actual amounts, comments, and overdue bills.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/settling')}>Settle a month</a>
			<span>Who pays whom, marking a month settled, and reopening it.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/bank')}>Connect your bank</a>
			<span>SimpleFIN Bridge, Sync now, and Needs attention.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/manual')}>Manual accounts and predictions</a>
			<span>Accounts you keep by hand, and confirming or adjusting predictions.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/promotions')}>0% promotions</a>
			<span>The payoff plan, the warning, and back-interest.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/loans')}>Loans</a>
			<span>Each payment's split, escrow, interest, and pay faster or save.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/savings')}>Savings</a>
			<span>The rate, interest earned, and whether savings cover the 0% payoffs.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/finance-days')}>Finance days</a>
			<span>When payments are due, and when they are covered.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/linking')}>Link transactions and auto-confirm</a>
			<span>Links to bills and payments, suggestions, and auto-confirm.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/sharing')}>Share an account</a>
			<span>View and edit rights, and what a shared bill shows.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/finance-day')}>The finance day</a>
			<span>Budget panels, spending, pay, expected transactions, and the look-ahead.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/ai')}>Connect an AI app</a>
			<span>Let an AI app read, and change, your myFi data.</span>
		</li>
		<li>
			<a href={resolve('/(app)/help/offline')}>Using myFi without a connection</a>
			<span>What works offline and what needs a connection.</span>
		</li>
	</ul>
</Card>

<style>
	ul {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		padding: 0;
		margin: 0;
		list-style: none;
	}
	li a {
		display: block;
	}
	li span {
		color: var(--muted);
	}
</style>
