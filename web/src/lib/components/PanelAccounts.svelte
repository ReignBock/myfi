<script lang="ts">
	import { resolve } from '$app/paths';

	// The accounts a finance day tab counts, under the tabs: each opens its
	// account. On a phone the row scrolls sideways, like the tabs.
	let { accounts }: { accounts: { id: number; shownName: string }[] } = $props();
</script>

<ul aria-label="Accounts in this tab">
	{#each accounts as a (a.id)}
		<li><a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a></li>
	{/each}
</ul>

<style>
	ul {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin: var(--space-3) 0 0;
		padding: 0;
		list-style: none;
	}
	li {
		flex-shrink: 0;
	}
	a {
		display: block;
		padding: var(--space-1) var(--space-3);
		border: 1px solid var(--border);
		border-radius: 999px;
		color: var(--text);
		font-size: var(--text-sm);
		text-decoration: none;
		white-space: nowrap;
	}
	a:hover {
		background: var(--surface2);
	}
	@media (max-width: 767px) {
		ul {
			flex-wrap: nowrap;
			overflow-x: auto;
			scrollbar-width: none;
		}
	}
</style>
