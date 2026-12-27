<script lang="ts">
	import type { IconName } from './nav';

	// The phone tab bar's icons: plain strokes in the text colour.
	let { name }: { name: IconName } = $props();
</script>

<svg
	viewBox="0 0 24 24"
	width="22"
	height="22"
	fill="none"
	stroke="currentColor"
	aria-hidden="true"
>
	{#if name === 'overview'}
		<path stroke-width="2" d="M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z" />
	{:else if name === 'accounts'}
		<rect stroke-width="2" x="3" y="5" width="18" height="14" rx="2" />
		<path stroke-width="2" d="M3 10h18M7 15h4" />
	{:else if name === 'add'}
		<path stroke-width="2.5" d="M12 5v14M5 12h14" />
	{:else if name === 'finance-day'}
		<rect stroke-width="2" x="3" y="5" width="18" height="16" rx="2" />
		<path stroke-width="2" d="M3 10h18M8 3v4M16 3v4" />
	{:else}
		<path stroke-width="2" stroke-linejoin="round" d="M5 3h14v18l-3.5-2-3.5 2-3.5-2L5 21z" />
		<path stroke-width="2" d="M9 8h6M9 12h6" />
	{/if}
</svg>
