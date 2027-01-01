<script lang="ts">
	import { splitSegments, splitText } from '#lib/loan.ts';

	// One payment's split into principal, interest and escrow as one bar.
	// The bar is SVG with classes only: the Content Security Policy blocks
	// inline styles. A surface-colored stroke leaves a 2px gap between
	// segments. With legend, each segment's amount is a text label under the
	// bar, so nothing depends on color alone; without it, the bar's label
	// reads the split.
	let {
		split,
		currency,
		thin = false,
		legend = false
	}: {
		split: { principalCents: number; interestCents: number; escrowCents: number };
		/** The account's currency, such as USD. */
		currency: string;
		thin?: boolean;
		legend?: boolean;
	} = $props();

	const segments = $derived(splitSegments(split, currency));
</script>

{#if segments.length === 0}
	<p class="none">No payment</p>
{:else}
	<svg
		class={['bar', { thin }]}
		viewBox="0 0 100 10"
		preserveAspectRatio="none"
		role="img"
		aria-label={splitText(split, currency)}
	>
		{#each segments as s (s.key)}
			<rect class={s.key} x={s.x} y="0" width={s.width} height="10"><title>{s.label}</title></rect>
		{/each}
	</svg>
	{#if legend}
		<ul class="legend">
			{#each segments as s (s.key)}
				<li><span class="swatch {s.key}" aria-hidden="true"></span>{s.label}</li>
			{/each}
		</ul>
	{/if}
{/if}

<style>
	.bar {
		display: block;
		width: 100%;
		height: var(--space-5);
		border-radius: var(--radius);
	}
	.bar.thin {
		height: var(--space-3);
	}
	rect {
		stroke: var(--surface);
		stroke-width: 2px;
		vector-effect: non-scaling-stroke;
	}
	.principal {
		fill: var(--split-principal);
		background: var(--split-principal);
	}
	.interest {
		fill: var(--split-interest);
		background: var(--split-interest);
	}
	.escrow {
		fill: var(--split-escrow);
		background: var(--split-escrow);
	}
	.legend {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-3);
		margin: var(--space-2) 0 0;
		padding: 0;
		list-style: none;
		font-size: var(--text-sm);
	}
	.legend li {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.swatch {
		display: inline-block;
		width: var(--space-3);
		height: var(--space-3);
	}
	.none {
		margin: 0;
		color: var(--muted);
		font-size: var(--text-xs);
	}
</style>
