<script lang="ts">
	import type { Snippet } from 'svelte';
	import Sidebar from './Sidebar.svelte';
	import TabBar from './TabBar.svelte';

	// path is the current URL path. groups is the person's split groups.
	let {
		path,
		groups = [],
		children
	}: { path: string; groups?: { id: number; name: string }[]; children: Snippet } = $props();
</script>

<Sidebar {path} {groups} />
<main>{@render children()}</main>
<TabBar {path} />

<style>
	main {
		padding: var(--space-3);
		/* Room for the fixed tab bar on phones. */
		padding-bottom: calc(var(--space-5) * 3);
		max-width: 960px;
	}
	@media (min-width: 768px) {
		main {
			margin-left: 220px;
			padding: var(--space-4);
		}
	}
</style>
