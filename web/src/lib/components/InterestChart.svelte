<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import { interestBars } from '#lib/savings.ts';
	import Button from './Button.svelte';

	type InterestMonth = components['schemas']['InterestMonth'];

	// The interest earned in each month of a year: one bar per month in one
	// color, a dashed outline for a month whose interest has not posted yet.
	// Pointing at or tapping a month reads its amount under the chart. The
	// chart is SVG with classes only: the Content Security Policy blocks
	// inline styles. "Show as table" lists the same amounts.
	let {
		months,
		year,
		currency
	}: {
		months: InterestMonth[];
		year: number;
		/** The account's currency, such as USD. */
		currency: string;
	} = $props();

	const uid = $props.id();
	const height = 100;
	const gap = 0.25;
	const bars = $derived(interestBars(months, currency));
	const n = $derived(bars.length);
	// A pending month's outline is as tall as the latest month with interest.
	const pendingHeight = $derived(bars.findLast((b) => b.heightPct > 0)?.heightPct ?? height);

	let active = $state<number | null>(null);
	const shown = $derived(active != null ? bars[active] : undefined);
	let table = $state(false);

	const names = [
		'January',
		'February',
		'March',
		'April',
		'May',
		'June',
		'July',
		'August',
		'September',
		'October',
		'November',
		'December'
	];

	function readout(i: number): string {
		const b = bars[i]!;
		const name = names[i] ?? b.label;
		if (b.pending) return `${name}: not posted yet`;
		if (b.future) return `${name}: still to come`;
		return `${name}: ${b.amountText}`;
	}

	function pick(e: PointerEvent) {
		const svg = e.currentTarget as SVGSVGElement;
		const box = svg.getBoundingClientRect();
		if (box.width === 0 || n === 0) return;
		const i = Math.floor(((e.clientX - box.left) / box.width) * n);
		active = Math.min(n - 1, Math.max(0, i));
	}
</script>

<div class="interest">
	<svg
		class="chart"
		viewBox="0 0 {n} {height}"
		preserveAspectRatio="none"
		role="img"
		aria-labelledby="{uid}-title"
		onpointermove={pick}
		onpointerdown={pick}
		onpointerleave={() => (active = null)}
	>
		<title id="{uid}-title">Interest earned each month in {year}</title>
		{#each bars as b, i (i)}
			{#if b.pending}
				<rect
					class="pending"
					x={i + gap / 2}
					y={height - pendingHeight}
					width={1 - gap}
					height={pendingHeight}
				/>
			{:else if b.heightPct > 0}
				<rect
					class="bar"
					x={i + gap / 2}
					y={height - b.heightPct}
					width={1 - gap}
					height={b.heightPct}
				/>
			{/if}
		{/each}
		{#if active != null}
			<rect class="active" x={active} y="0" width="1" {height} />
		{/if}
	</svg>
	<p class="months" aria-hidden="true">
		{#each bars as b, i (i)}
			<span><span class="long">{b.label}</span><span class="short">{b.label[0]}</span></span>
		{/each}
	</p>
	<p class="readout" aria-live="polite">
		{#if active != null && shown}
			{readout(active)}
		{:else}
			<span class="muted">Point at or tap a month to read its interest.</span>
		{/if}
	</p>

	<div class="buttons">
		<Button variant="secondary" expanded={table} onclick={() => (table = !table)}>
			{table ? 'Hide table' : 'Show as table'}
		</Button>
	</div>
	{#if table}
		<table>
			<caption class="visually-hidden">Interest earned each month in {year}</caption>
			<thead>
				<tr>
					<th scope="col">Month</th>
					<th scope="col">Interest</th>
				</tr>
			</thead>
			<tbody>
				{#each bars as b, i (i)}
					{#if !b.future}
						<tr>
							<th scope="row">{names[i]}</th>
							<td>{b.pending ? 'Not posted yet' : b.amountText}</td>
						</tr>
					{/if}
				{/each}
			</tbody>
		</table>
	{/if}
</div>

<style>
	p {
		margin: 0;
	}
	.chart {
		display: block;
		width: 100%;
		height: 120px;
		border-bottom: 1px solid var(--border);
		touch-action: pan-y;
	}
	.bar {
		fill: var(--split-principal);
	}
	.pending {
		fill: none;
		stroke: var(--split-principal);
		stroke-width: 1px;
		stroke-dasharray: 4 3;
		vector-effect: non-scaling-stroke;
	}
	.active {
		fill: none;
		stroke: var(--text);
		stroke-width: 1px;
		vector-effect: non-scaling-stroke;
	}
	.months {
		display: grid;
		grid-template-columns: repeat(12, 1fr);
		margin-top: var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
		text-align: center;
	}
	.long {
		display: none;
	}
	@media (min-width: 400px) {
		.long {
			display: inline;
		}
		.short {
			display: none;
		}
	}
	.readout {
		min-height: var(--space-5);
		margin-top: var(--space-2);
		font-size: var(--text-sm);
	}
	.muted {
		color: var(--muted);
	}
	.buttons {
		margin-top: var(--space-2);
	}
	table {
		width: 100%;
		margin-top: var(--space-3);
		border-collapse: collapse;
		font-size: var(--text-sm);
	}
	th,
	td {
		padding: var(--space-1) var(--space-2);
		border-bottom: 1px solid var(--border);
		text-align: right;
	}
	th[scope='row'],
	thead th:first-child {
		text-align: left;
		font-weight: 400;
	}
	thead th {
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
	}
</style>
