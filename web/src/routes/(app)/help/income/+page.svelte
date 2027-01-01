<!-- Written by web/help.mjs from docs/user/src/budget/income.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Income">
	<p>
		Income is for money that repeats, such as a salary. It is for planning: myFi counts it on your
		finance days and in the look-ahead. For money that comes once, add a transaction to the account
		instead.
	</p>
	<p>Open it from the sidebar. On a phone, tap your initial at the top right, then Income.</p>
	<p>
		You see the income of every checking and savings account you can see. Changing it needs edit
		rights on the account.
	</p>

	<h2>Add income</h2>
	<ol>
		<li>Tap Add income.</li>
		<li>Choose the account it Arrives in, and enter a Name and Each payment.</li>
		<li>Choose the Schedule: Every week, Every two weeks, Twice a month, or Once a month.</li>
		<li>
			Enter the days it needs and the First pay date. Enter the First day without pay when it stops.
		</li>
		<li>Choose what happens On a weekend or holiday.</li>
		<li>Check Next pay dates, then tap Add income.</li>
	</ol>
	<p>
		To change income, tap ... on its row, then Edit. To stop counting it, tap ... and Remove. Tap
		the menu button, then History, to see each change, who made it, and when.
	</p>

	<h2>Weekends and holidays</h2>
	<p>Banks do not move money on weekends and bank holidays. Choose what your employer does:</p>
	<ul>
		<li>
			Pay the business day before: pay due on a Sunday arrives on Friday. If that Friday is a
			holiday, it arrives on Thursday.
		</li>
		<li>Pay the business day after: pay due on a Saturday arrives on Monday.</li>
		<li>Keep the date: the date never moves.</li>
	</ul>
	<p>
		myFi knows the 11 Federal Reserve holidays: New Year's Day, Martin Luther King Jr. Day,
		Presidents Day, Memorial Day, Juneteenth, Independence Day, Labor Day, Columbus Day, Veterans
		Day, Thanksgiving, and Christmas. A holiday on a Sunday is kept on Monday. One on a Saturday
		does not move, because banks are open that Friday. Days off that only your employer keeps are
		not included.
	</p>
	<p>
		A date that moves can count toward an earlier finance day. With a finance day on the 1st, pay
		due Sunday the 3rd arrives on Friday the 1st, and counts toward the 1st.
	</p>

	<h2>The figures</h2>
	<ul>
		<li>Next pay: the next pay date with no deposit linked to it, and all the pay due that day.</li>
		<li>This month: all the pay your schedules bring this calendar month, arrived or not.</li>
	</ul>
	<p>
		When pay arrives, myFi links the deposit to its pay date. <a
			href={resolve('/(app)/help/finance-day')}
		>
			The finance day
		</a> says how, and asks about pay that is late.
	</p>
</HelpTopic>
