<script lang="ts">
	// The X at the top right of every popup. It closes the popup the same way
	// Escape does, so a person on a small screen always has a way out.
	let { onclick, disabled = false }: { onclick: () => void; disabled?: boolean } = $props();
</script>

<button type="button" class="close" aria-label="Close" {disabled} {onclick}>
	<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
		<path d="M6 6l12 12M18 6L6 18" stroke="currentColor" stroke-width="2" />
	</svg>
</button>

<style>
	.close {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 40px;
		height: 40px;
		padding: 0;
		border: none;
		border-radius: var(--radius);
		background: none;
		color: var(--muted);
		cursor: pointer;
	}
	.close:hover:not(:disabled) {
		background: var(--border);
		color: var(--text);
	}
	.close:disabled {
		cursor: default;
		opacity: 0.5;
	}
</style>
