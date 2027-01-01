<script lang="ts">
	// Switches between two views of a screen, such as Personal and Shared. Each is
	// a link, so Back, a reload and a shared link keep the view.
	let {
		views,
		current
	}: {
		/** Every href is resolved by the caller. */
		views: { id: string; label: string; href: string }[];
		current: string;
	} = $props();
</script>

<nav aria-label="View">
	<!-- eslint-disable svelte/no-navigation-without-resolve -- the caller resolves href -->
	{#each views as v (v.id)}
		<a href={v.href} aria-current={v.id === current ? 'page' : undefined}>{v.label}</a>
	{/each}
	<!-- eslint-enable svelte/no-navigation-without-resolve -->
</nav>

<style>
	nav {
		display: flex;
		align-self: flex-start;
		gap: var(--space-1);
	}
	a {
		display: flex;
		align-items: center;
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border-radius: var(--radius);
		color: var(--muted);
		text-decoration: none;
		font-size: var(--text-sm);
	}
	a[aria-current='page'] {
		background: var(--surface2);
		color: var(--text);
		font-weight: 600;
	}
</style>
