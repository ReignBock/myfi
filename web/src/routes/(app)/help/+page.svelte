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
