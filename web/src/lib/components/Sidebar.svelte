<script lang="ts">
	import { resolve } from '$app/paths';
	import { isActive, sidebarItems, type NavItem } from './nav';
	import ThemeButton from './ThemeButton.svelte';
	import { alertCount, waitingCount, waitingLabel } from '#lib/waiting.svelte.ts';
	import { backgroundApi, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { accountGroups } from '#lib/accountList.ts';
	import { accountHref } from '#lib/hrefs.ts';

	let {
		path,
		groups,
		groupId = null
	}: {
		path: string;
		groups: { id: number; name: string }[];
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

	// The number by All Suggestions, or by Overview while it is closed: the shell reads it on
	// each page change.
	const waiting = $derived(waitingCount());
	const alerts = $derived(alertCount());

	// Accounts lists each shown account under it, in the Accounts screen's
	// order. The list is read again on each page change while the sidebar
	// shows, so a new name or a hidden account follows. A failed read keeps
	// the last list.
	let accounts = $state<components['schemas']['Account'][]>([]);
	let accountsSeq = 0;
	$effect(() => {
		void path;
		if (wide) void loadAccounts();
	});
	async function loadAccounts() {
		const mine = ++accountsSeq;
		try {
			const list = await call(backgroundApi.GET('/accounts'));
			if (mine === accountsSeq) accounts = accountGroups(list).flatMap((g) => g.accounts);
		} catch {
			// The Accounts screen shows its own errors.
		}
	}

	type Child = {
		key: string;
		href: string;
		label: string;
		current: boolean;
		count: number;
	};

	// The groups sit under Splits when there are two or more to switch between
	// (groups are kept on Profile).
	const groupLinks = $derived(
		groups.length < 2
			? []
			: groups.map((g) => ({
					id: g.id,
					label: g.name,
					current: isActive(path, '/splits') && g.id === groupId
				}))
	);

	/** The links under item: its fixed children, or the accounts under Accounts. */
	function childrenOf(item: NavItem): Child[] {
		if (item.path === '/accounts') {
			return accounts.map((a) => {
				const href = accountHref(a.id);
				return { key: String(a.id), href, label: a.shownName, current: path === href, count: 0 };
			});
		}
		return (item.children ?? []).map((c) => ({
			key: c.path,
			href: resolve(c.route),
			label: c.label,
			current:
				isActive(path, c.path) && !(c.path === '/splits' && groupLinks.some((g) => g.current)),
			count: c.path === '/suggestions' ? waiting : 0
		}));
	}

	// A link with children shows them only when expanded. Until its arrow is
	// used, it is expanded while one of its children is the current page. Bills
	// starts expanded, so Splits is always one click away.
	let expanded = $state<Record<string, boolean>>({});
	function isOpen(item: NavItem): boolean {
		return (
			expanded[item.path] ?? (item.path === '/bills' || childrenOf(item).some((c) => c.current))
		);
	}
</script>

<nav class="sidebar" aria-label="Main">
	<div class="top">
		<p class="brand">myFi</p>
		<ThemeButton />
	</div>
	<ul>
		{#each sidebarItems as item (item.path)}
			{const kids = $derived(childrenOf(item))}
			{const hidden = $derived(isOpen(item) ? 0 : kids.reduce((n, k) => n + k.count, 0))}
			<li>
				<div class="row">
					<a
						href={resolve(item.route)}
						aria-current={isActive(path, item.path) && !kids.some((k) => k.current)
							? 'page'
							: undefined}
						aria-label={hidden > 0 ? `${item.label}, ${waitingLabel(hidden, alerts)}` : undefined}
					>
						<span class="label">{item.label}</span>
						{#if hidden > 0}
							<span class={['count', { alert: alerts > 0 }]} aria-hidden="true">{hidden}</span>
						{/if}
					</a>
					{#if kids.length > 0}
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
				{#if kids.length > 0 && isOpen(item)}
					<ul class="sub" id={`sub-${item.path.slice(1)}`}>
						{#each kids as child (child.key)}
							<li>
								<!-- eslint-disable svelte/no-navigation-without-resolve -- childrenOf resolves every href -->
								<a
									href={child.href}
									aria-current={child.current ? 'page' : undefined}
									aria-label={child.count > 0
										? `${child.label}, ${waitingLabel(child.count, alerts)}`
										: undefined}
								>
									<span class="label">{child.label}</span>
									{#if child.count > 0}
										<span class={['count', { alert: alerts > 0 }]} aria-hidden="true">
											{child.count}
										</span>
									{/if}
								</a>
								<!-- eslint-enable svelte/no-navigation-without-resolve -->
								{#if child.key === '/splits' && groupLinks.length > 0}
									<ul class="sub">
										{#each groupLinks as g (g.id)}
											<li>
												<a
													href={resolve(`/(app)/splits?group=${g.id}`)}
													aria-current={g.current ? 'page' : undefined}
												>
													<span class="label">{g.label}</span>
												</a>
											</li>
										{/each}
									</ul>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</li>
		{/each}
	</ul>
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
			width: var(--sidebar-width);
			padding: var(--space-3);
			background: var(--sidebar);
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
	/* The current page: a raised row with an accent edge, not a solid block. */
	a[aria-current='page'] {
		background: var(--surface2);
		color: var(--text);
		font-weight: 600;
		box-shadow: inset 3px 0 0 var(--accent);
	}
	/* A link with an arrow that shows the links under it. */
	.row {
		display: flex;
		align-items: center;
		gap: var(--space-1);
	}
	.row a {
		display: flex;
		flex: 1;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-2);
		min-width: 0;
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
	/* Links under another: indented past a guide line that joins them to it,
	   in smaller type. */
	.sub {
		margin: var(--space-1) 0 0 var(--space-4);
		padding-left: var(--space-2);
		border-left: 2px solid var(--border);
	}
	.sub a {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-2);
		padding-left: var(--space-3);
		font-size: var(--text-sm);
		white-space: nowrap;
	}
	/* A long account name ends in an ellipsis instead of widening the sidebar. */
	.label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.count {
		min-width: var(--space-4);
		padding: 0 var(--space-1);
		border-radius: var(--radius);
		background: var(--warning);
		color: var(--on-warning);
		font-size: var(--text-xs);
		font-weight: 600;
		text-align: center;
	}
	/* Red when any of them is an alert. */
	.count.alert {
		background: var(--needs);
		color: var(--on-needs);
	}
	/* The group the Splits page shows. */
	a[aria-current='true'] {
		color: var(--text);
		font-weight: 600;
	}
</style>
