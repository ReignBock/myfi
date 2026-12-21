<script lang="ts">
	import type { Snippet } from 'svelte';
	import OfflineBanner from './OfflineBanner.svelte';
	import Sidebar from './Sidebar.svelte';
	import TabBar from './TabBar.svelte';
	import TopBar from './TopBar.svelte';
	import { readsWaiting, refreshWaiting } from '#lib/waiting.svelte.ts';

	// path is the current URL path. groups is the person's split groups.
	// groupId is the group the Splits page shows, marked in the sidebar.
	let {
		path,
		groups = [],
		groupsError = false,
		groupId = null,
		name = null,
		children
	}: {
		path: string;
		groups?: { id: number; name: string }[];
		groupsError?: boolean;
		groupId?: number | null;
		/** The signed-in person's name, for the phone top bar. */
		name?: string | null;
		children: Snippet;
	} = $props();

	// The number of suggestions waiting shows in the sidebar and on the phone
	// Overview tab. It is read again on each page change, except where the
	// page reads the suggestions itself.
	$effect(() => {
		if (readsWaiting(path)) void refreshWaiting();
	});
</script>

<a class="skip" href="#main">Skip to content</a>
<TopBar {name} />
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
	/* The edge around the page's surface is the darkest shade; the surface
	   (Page) sits centered on it. On a phone the page fills the screen. */
	main {
		padding: var(--space-3);
		/* Room for the fixed tab bar on phones. */
		padding-bottom: calc(var(--space-5) * 3 + env(safe-area-inset-bottom));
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
