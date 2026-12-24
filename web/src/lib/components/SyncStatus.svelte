<script lang="ts">
	import { formatDateTime } from '#lib/dates.svelte.ts';

	// A sync's state as a dot and a few words (syncStatus): green when the last
	// sync is within a day, amber when it is older, never ran, or the bank is
	// disconnected. The exact time shows on hover.
	let { tone, text, at }: { tone: 'ok' | 'stale' | 'off'; text: string; at?: string } = $props();
</script>

<span class="status {tone}">
	<span class="dot" aria-hidden="true"></span>
	{#if at && tone !== 'off'}
		<time datetime={at} title={formatDateTime(at)}>{text}</time>
	{:else}
		{text}
	{/if}
</span>

<style>
	.status {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.dot {
		width: var(--space-2);
		height: var(--space-2);
		border-radius: 50%;
		background: var(--tag-manual);
	}
	.stale .dot,
	.off .dot {
		background: var(--attention);
	}
	.off {
		color: var(--attention);
	}
</style>
