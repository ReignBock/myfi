<script lang="ts">
	import { formatTime } from '#lib/dates.svelte.ts';
	import { online, savedAt } from '#lib/offline.ts';
	import { loadMe } from '#lib/session.ts';

	// Says when the pages show data saved on this device: without a
	// connection, or when the server could not be reached. The time is the
	// install time zone's on the person's clock, both from /me; until /me
	// answers, the device's time zone on a 12-hour clock.
	$effect(() => {
		loadMe().catch(() => {});
	});

	const text = $derived.by(() => {
		if ($savedAt) {
			const saved = `Showing what was saved at ${formatTime($savedAt)}. It may be out of date.`;
			// Back online, the saved data stays on screen until a page loads afresh.
			return $online ? saved : `You're offline. ${saved}`;
		}
		return $online ? '' : "You're offline.";
	});
</script>

<div role="status">
	{#if text}
		<p class="banner">{text}</p>
	{/if}
</div>

<style>
	.banner {
		margin: 0 0 var(--space-3);
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		font-size: var(--text-sm);
	}
</style>
