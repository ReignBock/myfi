<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import Button from './Button.svelte';
	import { isActive, sidebarItems, type NavItem } from './nav';
	import ThemeButton from './ThemeButton.svelte';
	import { refreshWaiting, sidebarReadsWaiting, waitingCount } from '#lib/waiting.svelte.ts';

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

	// The sidebar shows on wide screens only, the width its CSS uses.
	let wide = $state(false);
	$effect(() => {
		const mq = matchMedia('(min-width: 768px)');
		const update = () => (wide = mq.matches);
		update();
		mq.addEventListener('change', update);
		return () => mq.removeEventListener('change', update);
	});

	// The number by All Suggestions is read again on each page change while
	// the sidebar shows. Overview and Suggestions set it from their own read.
	$effect(() => {
		if (sidebarReadsWaiting(path, wide)) void refreshWaiting();
	});
	const waiting = $derived(waitingCount());

	// A link with children shows them only when expanded. Until its arrow is
	// used, it is expanded while one of its children is the current page.
	let expanded = $state<Record<string, boolean>>({});
	function isOpen(item: NavItem): boolean {
		return expanded[item.path] ?? (item.children ?? []).some((c) => isActive(path, c.path));
	}
</script>

<nav class="sidebar" aria-label="Main">
	<div class="top">
		<p class="brand">myFi</p>
		<ThemeButton />
	</div>
	<ul>
		{#each sidebarItems as item (item.path)}
			<li>
				<div class="row">
					<a
						href={resolve(item.route)}
						aria-current={isActive(path, item.path) ? 'page' : undefined}
					>
						{item.label}
					</a>
					{#if item.children}
						<button
							type="button"
							class="toggle"
							aria-expanded={isOpen(item)}
							aria-controls={`sub-${item.path.slice(1)}`}
							aria-label={`${item.label} links`}
							onclick={() => (expanded[item.path] = !isOpen(item))}
						>
							<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
								<path d="M6 4l4 4-4 4" fill="none" stroke="currentColor" stroke-width="2" />
							</svg>
						</button>
					{/if}
				</div>
				{#if item.children && isOpen(item)}
					<ul class="sub" id={`sub-${item.path.slice(1)}`}>
						{#each item.children as child (child.path)}
							<li>
								<a
									href={resolve(child.route)}
									aria-current={isActive(path, child.path) ? 'page' : undefined}
									aria-label={child.path === '/suggestions' && waiting > 0
										? `${child.label}, ${waiting} waiting`
										: undefined}
								>
									<span>{child.label}</span>
									{#if child.path === '/suggestions' && waiting > 0}
										<span class="count" aria-hidden="true">{waiting}</span>
									{/if}
								</a>
							</li>
						{/each}
					</ul>
				{/if}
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
	/* A link with an arrow that shows the links under it. */
	.row {
		display: flex;
		align-items: center;
		gap: var(--space-1);
	}
	.row a {
		flex: 1;
	}
	.toggle {
		display: flex;
		align-items: center;
		justify-content: center;
		width: var(--space-5);
		height: var(--space-5);
		padding: 0;
		border: none;
		border-radius: var(--radius);
		background: none;
		color: var(--muted);
		cursor: pointer;
	}
	.toggle:hover {
		background: var(--border);
	}
	.toggle[aria-expanded='true'] svg {
		transform: rotate(90deg);
	}
	/* A link under another: indented, smaller. */
	.sub {
		margin-top: var(--space-1);
	}
	.sub a {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-2);
		padding-left: var(--space-4);
		font-size: var(--text-sm);
		white-space: nowrap;
	}
	.count {
		min-width: var(--space-4);
		padding: 0 var(--space-1);
		border-radius: var(--radius);
		background: var(--border);
		color: var(--text);
		font-size: var(--text-xs);
		font-weight: 600;
		text-align: center;
	}
	a[aria-current='page'] .count {
		background: var(--on-accent);
		color: var(--accent);
	}
	/* The group the Splits page shows. */
	a[aria-current='true'] {
		color: var(--text);
		font-weight: 600;
	}
</style>
