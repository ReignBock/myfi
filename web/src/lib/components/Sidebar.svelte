<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import Button from './Button.svelte';
	import { isActive, sidebarItems } from './nav';
	import ThemeButton from './ThemeButton.svelte';

	let {
		path,
		groups,
		groupsError = false,
		groupId = null
	}: {
		path: string;
		groups: { id: number; name: string }[];
		groupsError?: boolean;
		groupId?: number | null;
	} = $props();
</script>

<nav class="sidebar" aria-label="Main">
	<div class="top">
		<p class="brand">myFi</p>
		<ThemeButton />
	</div>
	<ul>
		{#each sidebarItems as item (item.path)}
			<li>
				<a href={resolve(item.route)} aria-current={isActive(path, item.path) ? 'page' : undefined}>
					{item.label}
				</a>
			</li>
		{/each}
	</ul>
	<h2 class="heading">Groups</h2>
	{#if groupsError}
		<p class="note">Groups could not be loaded.</p>
		<div class="retry">
			<Button variant="secondary" onclick={() => refreshAll()}>Try again</Button>
		</div>
	{:else}
		<ul>
			{#each groups as g (g.id)}
				<li>
					<a
						href={resolve(`/(app)/splits?group=${g.id}`)}
						aria-current={g.id === groupId ? 'true' : undefined}
					>
						{g.name}
					</a>
				</li>
			{/each}
			<li>
				<a
					href={resolve('/(app)/groups/new')}
					aria-current={path === '/groups/new' ? 'page' : undefined}
				>
					New group
				</a>
			</li>
		</ul>
	{/if}
</nav>

<style>
	.sidebar {
		display: none;
	}
	@media (min-width: 768px) {
		.sidebar {
			display: block;
			position: fixed;
			inset: 0 auto 0 0;
			width: 220px;
			padding: var(--space-3);
			background: var(--surface);
			border-right: 1px solid var(--border);
			overflow-y: auto;
		}
	}
	.top {
		display: flex;
		align-items: center;
		justify-content: space-between;
		margin-bottom: var(--space-4);
	}
	.brand {
		margin: 0;
		font-weight: 700;
	}
	.heading {
		margin: var(--space-4) 0 var(--space-2);
		padding: 0 var(--space-3);
		font-size: var(--text-xs);
		color: var(--muted);
	}
	.note {
		margin: 0;
		padding: 0 var(--space-3);
		color: var(--muted);
	}
	.retry {
		margin-top: var(--space-2);
		padding: 0 var(--space-3);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		margin-bottom: var(--space-1);
	}
	a {
		display: block;
		padding: var(--space-2) var(--space-3);
		border-radius: var(--radius);
		color: var(--muted);
		text-decoration: none;
	}
	a[aria-current='page'] {
		background: var(--accent);
		color: var(--on-accent);
		font-weight: 600;
	}
	/* The group the Splits page shows. */
	a[aria-current='true'] {
		color: var(--text);
		font-weight: 600;
	}
</style>
