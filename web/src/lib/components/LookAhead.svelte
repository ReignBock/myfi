<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import {
		chart,
		flags,
		lineChoices,
		lineOf,
		lowestText,
		pointItems
	} from '#lib/financeDayScreen.ts';
	import { formatCents } from '#lib/money.ts';
	import Field from './Field.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type LookAhead = components['schemas']['LookAhead'];

	// Step 4: the panel's cash for the next year, one point per finance day.
	// The lowest point comes first, then the line, then each point with the
	// items behind it. The select switches from all the panel's cash to one
	// account's line. The chart is SVG with classes only: the Content
	// Security Policy blocks inline styles.
	let {
		lookAhead,
		accounts
	}: {
		lookAhead: LookAhead;
		accounts: { id: number; shownName: string }[];
	} = $props();

	const uid = $props.id();
	const size = { width: 320, height: 140, pad: 8 };

	let choice = $state('all');
	const choices = $derived(lineChoices(lookAhead, accounts));
	const line = $derived(lineOf(lookAhead, choice));
	const geo = $derived(chart(line.points, line.lowest, size));

	// The point the pointer is nearest, for the readout under the chart.
	let active = $state<number | null>(null);
	const shown = $derived(active != null ? line.points[active] : undefined);

	function nearest(e: PointerEvent) {
		const svg = e.currentTarget as SVGSVGElement;
		const box = svg.getBoundingClientRect();
		if (box.width === 0) return;
		const x = ((e.clientX - box.left) / box.width) * size.width;
		let best = 0;
		geo.dots.forEach((d, i) => {
			if (Math.abs(d.x - x) < Math.abs(geo.dots[best]!.x - x)) best = i;
		});
		active = best;
	}
</script>

<div class="lookahead">
	<p class="lowest">
		<span class="label">Lowest point</span>
		<strong>{lowestText(line.lowest)}</strong>
		{#each flags(line.lowest) as f (f)}<span class="tag">{f}</span>{/each}
	</p>

	<Field label="Line">
		{#snippet input({ id })}
			<select {id} bind:value={choice} onchange={() => (active = null)}>
				{#each choices as c (c.value)}
					<option value={c.value}>{c.label}</option>
				{/each}
			</select>
		{/snippet}
	</Field>

	<svg
		class="chart"
		viewBox="0 0 {size.width} {size.height}"
		role="img"
		aria-labelledby="{uid}-chart"
		onpointermove={nearest}
		onpointerdown={nearest}
		onpointerleave={() => (active = null)}
	>
		<title id="{uid}-chart">
			Balance at each finance day for a year. Lowest point {lowestText(line.lowest)}.
		</title>
		<line class="zero" x1={size.pad} x2={size.width - size.pad} y1={geo.zeroY} y2={geo.zeroY} />
		{#if shown && active != null}
			<line
				class="cross"
				x1={geo.dots[active]!.x}
				x2={geo.dots[active]!.x}
				y1={size.pad}
				y2={size.height - size.pad}
			/>
		{/if}
		<path class="trend" d={geo.path} />
		{#if shown && active != null}
			<circle class="dot" cx={geo.dots[active]!.x} cy={geo.dots[active]!.y} r="4" />
		{/if}
		<circle class="low" cx={geo.low.x} cy={geo.low.y} r="4" />
	</svg>
	<p class="readout" aria-live="polite">
		{#if shown}
			{formatDate(shown.on)}: {formatCents(shown.balanceCents)}
			{#each flags(shown) as f (f)}<span class="tag">{f}</span>{/each}
		{:else}
			<span class="muted">Point at the line to read a finance day.</span>
		{/if}
	</p>

	<details class="each">
		<summary class="toggle">Balance at each finance day</summary>
		<ul class="points" aria-label="Balance at each finance day">
			{#each line.points as p (p.on)}
				{@const items = pointItems(lookAhead, choice, p.on)}
				<li>
					<details>
						<summary>
							<span>{formatDate(p.on)}</span>
							<span class="amount">
								{formatCents(p.balanceCents)}
								{#each flags(p) as f (f)}<span class="tag">{f}</span>{/each}
							</span>
						</summary>
						{#if items.length === 0}
							<p class="muted">Nothing changes the balance before this day.</p>
						{:else}
							<ul class="items">
								{#each items as item, i (i)}
									<li>
										<span>
											{item.label}
											<span class="meta">{formatDate(item.on)}</span>
										</span>
										<span class="amount">
											{formatCents(item.amountCents)}
											{#each flags(item) as f (f)}<span class="tag">{f}</span>{/each}
										</span>
									</li>
								{/each}
							</ul>
						{/if}
					</details>
				</li>
			{/each}
		</ul>
	</details>
</div>

<style>
	p {
		margin: 0;
	}
	.lookahead {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.lowest .label {
		display: block;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.lowest strong {
		font-size: var(--text-md);
	}
	.chart {
		width: 100%;
		height: auto;
		max-width: 560px;
		touch-action: pan-y;
	}
	.zero {
		stroke: var(--border);
		stroke-width: 1;
	}
	.cross {
		stroke: var(--muted);
		stroke-width: 1;
	}
	.trend {
		fill: none;
		stroke: var(--accent);
		stroke-width: 2;
		stroke-linejoin: round;
		stroke-linecap: round;
	}
	.dot {
		fill: var(--accent);
		stroke: var(--surface);
		stroke-width: 2;
	}
	.each > .toggle {
		color: var(--accent);
	}
	.low {
		fill: var(--attention);
		stroke: var(--surface);
		stroke-width: 2;
	}
	.readout {
		min-height: var(--space-4);
		font-size: var(--text-sm);
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		display: block;
		font-size: var(--text-xs);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.points > li + li {
		border-top: 1px solid var(--border);
	}
	summary {
		display: flex;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-2) 0;
		cursor: pointer;
	}
	.items li {
		display: flex;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-1) 0 var(--space-1) var(--space-3);
		font-size: var(--text-sm);
	}
	.amount {
		text-align: right;
		white-space: nowrap;
	}
	.tag {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
</style>
