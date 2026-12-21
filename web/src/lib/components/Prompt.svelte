<script lang="ts">
	// One line for something waiting on the person: a dot, a short statement,
	// and one button. The button opens a popup or a tab with the full list.
	let {
		text,
		action,
		popup = false,
		onclick
	}: {
		text: string;
		action: string;
		/** The button opens a popup. */
		popup?: boolean;
		onclick: (e: MouseEvent) => void;
	} = $props();
</script>

<div class="prompt">
	<p><span class="dot" aria-hidden="true"></span>{text}</p>
	<button type="button" aria-haspopup={popup ? 'dialog' : undefined} {onclick}>{action}</button>
</div>

<style>
	.prompt {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-2) var(--space-3);
		border: 1px solid color-mix(in srgb, var(--attention) 40%, var(--border));
		border-radius: var(--radius);
		background: color-mix(in srgb, var(--attention) 8%, var(--surface));
	}
	p {
		margin: 0;
	}
	.dot {
		display: inline-block;
		width: 8px;
		height: 8px;
		margin-right: var(--space-2);
		border-radius: 50%;
		background: var(--attention);
	}
	button {
		flex-shrink: 0;
		min-height: 36px;
		padding: 0 var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface2);
		color: var(--text);
		font: inherit;
		font-size: var(--text-sm);
		font-weight: 600;
		cursor: pointer;
	}
	button:hover {
		background: var(--border);
	}
</style>
