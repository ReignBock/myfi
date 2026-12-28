<script lang="ts">
	import { untrack } from 'svelte';
	import { navigating } from '$app/state';
	import { notice, withLine, type NoticeLine } from '#lib/notice.svelte.ts';
	import CloseButton from './CloseButton.svelte';

	// Says what there is to say about something else on the screen that shows, once:
	// the next screen starts without it. It stays in view until it is closed.
	// On the way to another screen a line waits, as this one is about to go.
	let said = $state.raw<NoticeLine[]>([]);

	$effect(() => {
		const lines = notice.lines;
		if (lines.length === 0 || navigating.to !== null) return;
		said = lines.reduce(
			withLine,
			untrack(() => said)
		);
		notice.lines = [];
	});
</script>

{#if said.length > 0}
	<div class="notice">
		<div role="status">
			{#each said as line (line.key)}<p>{line.text}</p>{/each}
		</div>
		<CloseButton onclick={() => (said = [])} />
	</div>
{/if}

<style>
	.notice {
		position: sticky;
		top: var(--space-2);
		z-index: 1;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2);
		margin-bottom: var(--space-3);
		padding: var(--space-1) var(--space-1) var(--space-1) var(--space-3);
		border: 1px solid var(--border);
		border-left: 2px solid var(--attention);
		border-radius: var(--radius);
		background: var(--surface);
	}
	[role='status'] {
		display: grid;
		gap: var(--space-1);
		min-width: 0;
		overflow-wrap: anywhere;
	}
	p {
		margin: 0;
	}
</style>
