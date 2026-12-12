<script lang="ts">
	import { resolve } from '$app/paths';
	import { isActive, tabs } from './nav';

	let { path }: { path: string } = $props();
</script>

<nav class="tabbar" aria-label="Main">
	{#each tabs as item (item.href)}
		<a href={resolve(item.href)} aria-current={isActive(path, item.href) ? 'page' : undefined}>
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
