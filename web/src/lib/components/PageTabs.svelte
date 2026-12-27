<script lang="ts">
	import { page } from '$app/state';
	import { tabHref } from '#lib/tabs.ts';

	// A screen's tabs: links that set ?tab=<id> on the address (tabs.ts), so
	// Back, a reload and a shared link keep the open tab, and each tab is a
	// step in the history. A tab with an href opens that screen instead. On a
	// phone the strip scrolls sideways.
	let {
		label,
		tabs,
		current
	}: {
		label: string;
		/** Every href is resolved by the caller. */
		tabs: { id: string; label: string; href?: string }[];
		current: string;
	} = $props();

	const ids = $derived(tabs.map((t) => t.id));
</script>

<nav class="tabs" aria-label={label}>
	<!-- eslint-disable svelte/no-navigation-without-resolve -- the caller resolves an href, and tabHref keeps the current page's resolved path -->
	{#each tabs as t (t.id)}
		<a
			href={t.href ?? tabHref(page.url, t.id, ids)}
			aria-current={t.id === current ? 'page' : undefined}
			data-sveltekit-noscroll
		>
			{t.label}
		</a>
	{/each}
	<!-- eslint-enable svelte/no-navigation-without-resolve -->
</nav>

<style>
	.tabs {
		display: flex;
		gap: var(--space-1);
		margin: var(--space-4) 0 0;
		/* A shadow, not a border: the strip scrolls, so it would clip a tab's
		   underline that sat on its border. */
		box-shadow: inset 0 -1px 0 var(--border);
		overflow-x: auto;
		scrollbar-width: none;
	}
	a {
		flex-shrink: 0;
		padding: var(--space-2) var(--space-3);
		border-bottom: 2px solid transparent;
		color: var(--muted);
		font-weight: 500;
		text-decoration: none;
		white-space: nowrap;
	}
	@media (max-width: 767px) {
		a {
			display: inline-flex;
			align-items: center;
			min-height: 44px;
		}
	}
	a:hover {
		color: var(--text);
	}
	a[aria-current='page'] {
		border-bottom-color: var(--accent);
		color: var(--text);
		font-weight: 600;
	}
</style>
