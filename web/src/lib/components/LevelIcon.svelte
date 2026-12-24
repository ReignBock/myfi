<script lang="ts">
	// The two marks for what waits on the person: a red circle for an alert
	// (something went wrong or a date passed), a yellow triangle for a warning
	// (it needs an answer or a check). label names it where nothing beside it
	// does.
	let { level, label }: { level: 'alert' | 'warning'; label?: string } = $props();
</script>

<svg
	class={level}
	viewBox="0 0 20 20"
	width="20"
	height="20"
	role={label ? 'img' : undefined}
	aria-label={label}
	aria-hidden={label ? undefined : 'true'}
>
	{#if level === 'alert'}
		<circle class="shape" cx="10" cy="10" r="8.5" />
		<path class="mark" d="M10 5.5v5.5M10 14.2v.1" />
	{:else}
		<path class="shape" d="M10 2.2 18.3 17H1.7z" />
		<path class="mark" d="M10 7.5v4.3M10 14.4v.1" />
	{/if}
</svg>

<style>
	svg {
		flex: none;
		vertical-align: middle;
	}
	.shape {
		stroke-width: 1.5;
		stroke-linejoin: round;
	}
	.mark {
		fill: none;
		stroke-width: 2;
		stroke-linecap: round;
	}
	.alert .shape {
		fill: var(--needs);
		stroke: var(--needs);
	}
	.alert .mark {
		stroke: var(--on-needs);
	}
	.warning .shape {
		fill: var(--warning);
		stroke: var(--warning-edge);
	}
	.warning .mark {
		stroke: var(--on-warning);
	}
</style>
