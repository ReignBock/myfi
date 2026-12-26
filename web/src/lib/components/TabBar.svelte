<script lang="ts">
	import { resolve } from '$app/paths';
	import { lastGroup } from '#lib/lastGroup.ts';
	import { alertCount, waitingCount, waitingLabel } from '#lib/waiting.svelte.ts';
	import Icon from './Icon.svelte';
	import { isActive, tabs } from './nav';

	// The phone tab bar: Overview, Accounts, Add, Finance day, Splits, each an
	// icon over its label. Add is the round accent button in the middle and
	// opens the bill form for the group last shown on Splits. Overview carries
	// the number waiting, red when any is an alert.
	let { path }: { path: string } = $props();

	const waiting = $derived(waitingCount());
	const alerts = $derived(alertCount());

	function href(item: (typeof tabs)[number]): string {
		const base = resolve(item.route);
		return item.path === '/add' && $lastGroup ? `${base}?group=${$lastGroup}` : base;
	}

	function name(item: (typeof tabs)[number]): string | undefined {
		if (item.path === '/overview' && waiting > 0)
			return `Overview, ${waitingLabel(waiting, alerts)}`;
		if (item.path === '/add') return item.label;
		return undefined;
	}
</script>

<nav class="tabbar" aria-label="Main">
	<!-- eslint-disable svelte/no-navigation-without-resolve -- href() resolves the route -->
	{#each tabs as item (item.path)}
		<a
			href={href(item)}
			class={{ add: item.path === '/add' }}
			aria-label={name(item)}
			aria-current={isActive(path, item.path) ? 'page' : undefined}
		>
			<span class="icon"><Icon name={item.icon!} /></span>
			{#if item.path !== '/add'}<span class="label">{item.label}</span>{/if}
			{#if item.path === '/overview' && waiting > 0}
				<span class={['badge', { alert: alerts > 0 }]} aria-hidden="true">{waiting}</span>
			{/if}
		</a>
	{/each}
	<!-- eslint-enable svelte/no-navigation-without-resolve -->
</nav>

<style>
	.tabbar {
		position: fixed;
		inset: auto 0 0 0;
		display: grid;
		grid-template-columns: repeat(5, 1fr);
		align-items: center;
		height: calc(64px + env(safe-area-inset-bottom));
		padding-bottom: env(safe-area-inset-bottom);
		border-top: 1px solid var(--border);
		background: var(--sidebar);
		z-index: 1;
	}
	a {
		position: relative;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 2px;
		padding: var(--space-1) 0;
		color: var(--muted);
		font-size: 11px;
		font-weight: 500;
		text-decoration: none;
	}
	a[aria-current='page'] {
		color: var(--accent);
		font-weight: 600;
	}
	.icon {
		display: grid;
		place-items: center;
	}
	/* Add: the one accent button, raised a little above the bar. */
	.add .icon {
		width: 52px;
		height: 52px;
		margin-top: -18px;
		border-radius: 50%;
		background: var(--accent);
		color: var(--on-accent);
		box-shadow: 0 0 0 6px var(--sidebar);
	}
	.badge {
		position: absolute;
		top: 0;
		left: calc(50% + 6px);
		min-width: 16px;
		height: 16px;
		padding: 0 4px;
		border-radius: 8px;
		background: var(--warning);
		color: var(--on-warning);
		font-size: 10px;
		font-weight: 700;
		line-height: 16px;
		text-align: center;
	}
	.badge.alert {
		background: var(--needs);
		color: var(--on-needs);
	}
	@media (min-width: 768px) {
		.tabbar {
			display: none;
		}
	}
</style>
