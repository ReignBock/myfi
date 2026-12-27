<script lang="ts">
	import { resolve } from '$app/paths';
	import PageTabs from './PageTabs.svelte';

	// Switches between Bills and Splits on a phone, whose tab bar has one place
	// for both. The sidebar has a link to each.
	let { current }: { current: 'bills' | 'splits' } = $props();

	const tabs = [
		{ id: 'bills', label: 'Bills', href: resolve('/(app)/bills') },
		{ id: 'splits', label: 'Splits', href: resolve('/(app)/splits') }
	];
</script>

<div class="phone"><PageTabs label="Bills and splits" {tabs} {current} /></div>

<style>
	.phone {
		margin: calc(-1 * var(--space-4)) 0 var(--space-3);
	}
	@media (min-width: 768px) {
		.phone {
			display: none;
		}
	}
</style>
