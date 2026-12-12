<script lang="ts">
	import { resolve } from '$app/paths';
	import { lastGroup } from '#lib/lastGroup.ts';
	import { isActive, tabs } from './nav';

	let { path }: { path: string } = $props();

	// Add opens the form for the group last shown on Splits.
	function href(item: (typeof tabs)[number]): string {
		const base = resolve(item.route);
		return item.path === '/add' && $lastGroup ? `${base}?group=${$lastGroup}` : base;
	}
</script>

<nav class="tabbar" aria-label="Main">
	{#each tabs as item (item.path)}
		<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- href() resolves the route -->
		<a href={href(item)} aria-current={isActive(path, item.path) ? 'page' : undefined}>
			{item.label}
		</a>
	{/each}
</nav>

<style>
	.tabbar {
		position: fixed;
		inset: auto 0 0 0;
		display: flex;
		background: var(--surface);
		border-top: 1px solid var(--border);
		padding-bottom: env(safe-area-inset-bottom);
	}
	a {
		flex: 1;
		padding: var(--space-3) 0;
		text-align: center;
		font-size: var(--text-xs);
		color: var(--muted);
		text-decoration: none;
	}
	a[aria-current='page'] {
		color: var(--accent);
		font-weight: 600;
	}
	@media (min-width: 768px) {
		.tabbar {
			display: none;
		}
	}
</style>
