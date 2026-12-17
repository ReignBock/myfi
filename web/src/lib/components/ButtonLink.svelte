<script lang="ts">
	import type { Snippet } from 'svelte';

	// A link that looks like a Button. Use it for navigation.
	let {
		href,
		variant = 'primary',
		children
	}: { href: string; variant?: 'primary' | 'secondary'; children: Snippet } = $props();
</script>

<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- a plain path the server owns, not an app route -->
<a class="button {variant}" {href}>{@render children()}</a>

<style>
	.button {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: 1px solid transparent;
		border-radius: var(--radius);
		font-size: var(--text-sm);
		font-weight: 600;
		text-decoration: none;
	}
	.primary {
		background: var(--accent);
		color: var(--on-accent);
	}
	.secondary {
		background: var(--surface);
		color: var(--text);
		border-color: var(--border);
	}
</style>
