<script lang="ts">
	import type { Snippet } from 'svelte';
	import OfflineBanner from './OfflineBanner.svelte';
	import Sidebar from './Sidebar.svelte';
	import TabBar from './TabBar.svelte';

	// path is the current URL path. groups is the person's split groups.
	// groupId is the group the Splits page shows, marked in the sidebar.
	let {
		path,
		groups = [],
		groupsError = false,
		groupId = null,
		children
	}: {
		path: string;
		groups?: { id: number; name: string }[];
		groupsError?: boolean;
		groupId?: number | null;
		children: Snippet;
	} = $props();
</script>

<a class="skip" href="#main">Skip to content</a>
<Sidebar {path} {groups} {groupsError} {groupId} />
<main id="main" tabindex="-1">
	<OfflineBanner />
	{@render children()}
</main>
<TabBar {path} />

<style>
	.skip {
		position: absolute;
		left: var(--space-3);
		top: var(--space-2);
		padding: var(--space-2) var(--space-3);
		border-radius: var(--radius);
		background: var(--accent);
		color: var(--on-accent);
		font-weight: 600;
		z-index: 1;
		transform: translateY(-200%);
	}
	.skip:focus {
		transform: none;
	}
	main {
		padding: var(--space-3);
		/* Room for the fixed tab bar on phones. */
		padding-bottom: calc(var(--space-5) * 3 + env(safe-area-inset-bottom));
		max-width: 1600px;
	}
	main:focus {
		outline: none;
	}
	@media (min-width: 768px) {
		main {
			margin-left: var(--sidebar-width);
			padding: var(--space-4);
		}
	}
</style>
