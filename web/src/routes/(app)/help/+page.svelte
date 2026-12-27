<script lang="ts">
	import { resolve } from '$app/paths';
	import Page from '#lib/components/Page.svelte';
</script>

<svelte:head><title>Help - myFi</title></svelte:head>

<Page title="Help">
	<table class="data topics">
		<thead>
			<tr><th scope="col">Topic</th></tr>
		</thead>
		<tbody>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/install')}>Add myFi to your home screen</a><span
						class="note"
					>
						Open myFi from an icon, full screen.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/dates')}>Dates and times</a><span class="note">
						The date format, the clock, and the theme.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/bills')}>Add and change bills</a><span class="note">
						Add, edit, and delete bills, and see who changed what.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/splitting')}>How bills are split</a><span class="note">
						Bill types, percentages, and cents that do not divide evenly.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/expected')}>Recurring bills and expected amounts</a><span
						class="note"
					>
						Expected and actual amounts, comments, and overdue bills.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/settling')}>Settle a month</a><span class="note">
						Who pays whom, marking a month settled, and reopening it.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/bank')}>Connect your bank</a><span class="note">
						SimpleFIN Bridge, Sync now, and bank errors.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/manual')}>Manual accounts and predictions</a><span
						class="note"
					>
						Manual accounts, and confirming or adjusting predictions.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/promotions')}>0% promotions</a><span class="note">
						The payoff plan, the warning, and back-interest.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/loans')}>Loans</a><span class="note">
						Each payment's split, escrow, interest, and pay faster or save.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/savings')}>Savings</a><span class="note">
						The rate, interest earned, and whether savings cover the 0% payoffs.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/finance-days')}>Finance days</a><span class="note">
						When payments are due, and when they are covered.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/linking')}>Link transactions and auto-confirm</a><span
						class="note"
					>
						Links to bills and payments, suggestions, and auto-confirm.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/sharing')}>Share an account</a><span class="note">
						View and edit rights, and what a shared bill shows.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/income')}>Income</a><span class="note">
						Your pay, its schedule, and what weekends and holidays do to it.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/finance-day')}>The finance day</a><span class="note">
						Budget panels, spending, pay, expected transactions, and the look-ahead.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/ai')}>Connect an AI app</a><span class="note">
						Let an AI app read, and change, your myFi data.
					</span>
				</td>
			</tr>
			<tr>
				<td class="desc">
					<a href={resolve('/(app)/help/offline')}>Using myFi without a connection</a><span
						class="note"
					>
						What works offline and what needs a connection.
					</span>
				</td>
			</tr>
		</tbody>
	</table>
</Page>

<style>
	.topics {
		max-width: 72ch;
	}
	.topics .note {
		display: block;
		margin: var(--space-1) 0 0;
	}
</style>
