<script lang="ts">
	import TagTip from './TagTip.svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { exactDollars } from '#lib/expectedMatch.ts';
	import { monthYear, scheduleColumns } from '#lib/loan.ts';
	import Button from './Button.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type LoanPayment = components['schemas']['LoanPayment'];

	// The whole loan: one thin column per payment, principal at the bottom,
	// then interest, then escrow. A line marks today; estimated columns are
	// lighter. Pointing at or tapping a column reads its month and split under
	// the chart. The chart is SVG with classes only: the Content Security
	// Policy blocks inline styles. "Show as table" lists every payment.
	// With withTable, the table of every payment always shows under the chart.
	let { payments, withTable = false }: { payments: LoanPayment[]; withTable?: boolean } = $props();

	const uid = $props.id();
	const height = 100;
	const chart = $derived(scheduleColumns(payments, height));
	const n = $derived(chart.columns.length);
	// Columns of a short loan get a gap; hundreds of columns touch.
	const gap = $derived(n > 60 ? 0 : 0.2);
	const hasEscrow = $derived(payments.some((p) => p.escrowCents > 0));
	const hasExtra = $derived(payments.some((p) => p.extraCents > 0));

	let active = $state<number | null>(null);
	const shown = $derived(active != null ? chart.columns[active] : undefined);
	let table = $state(false);

	function pick(e: PointerEvent) {
		const svg = e.currentTarget as SVGSVGElement;
		const box = svg.getBoundingClientRect();
		if (box.width === 0 || n === 0) return;
		const i = Math.floor(((e.clientX - box.left) / box.width) * n);
		active = Math.min(n - 1, Math.max(0, i));
	}
</script>

<div class="schedule">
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
		<title id="{uid}-title">
			Each payment's principal, interest and escrow, {n} payments from {n > 0
				? monthYear(chart.columns[0]!.on)
				: ''} to {n > 0 ? monthYear(chart.columns[n - 1]!.on) : ''}.
		</title>
		{#each chart.columns as c, i (c.on)}
			<g class="col" class:estimated={c.estimated}>
				{#each c.rects as r (r.key)}
					<rect class={r.key} x={i + gap / 2} y={r.y} width={1 - gap} height={r.height} />
				{/each}
			</g>
		{/each}
		{#if active != null}
			<rect class="active" x={active} y="0" width="1" {height} />
		{/if}
		{#if chart.todayIndex > 0 && chart.todayIndex < n}
			<line class="today" x1={chart.todayIndex} x2={chart.todayIndex} y1="0" y2={height} />
		{/if}
	</svg>
	{#if n > 0}
		<p class="axis" aria-hidden="true">
			<span>{monthYear(chart.columns[0]!.on)}</span>
			<span>{monthYear(chart.columns[n - 1]!.on)}</span>
		</p>
	{/if}
	<p class="readout" aria-live="polite">
		{#if shown}
			{shown.text}
		{:else}
			<span class="muted">Point at or tap a column to read its payment.</span>
		{/if}
	</p>
	<ul class="legend">
		<li><span class="swatch principal" aria-hidden="true"></span>Principal</li>
		<li><span class="swatch interest" aria-hidden="true"></span>Interest</li>
		{#if hasEscrow}<li><span class="swatch escrow" aria-hidden="true"></span>Escrow</li>{/if}
		{#if chart.todayIndex > 0 && chart.todayIndex < n}
			<li><span class="swatch now" aria-hidden="true"></span>Today; later columns are estimates</li>
		{/if}
	</ul>

	{#if !withTable}
		<div class="buttons">
			<Button variant="secondary" expanded={table} onclick={() => (table = !table)}>
				{table ? 'Hide table' : 'Show as table'}
			</Button>
		</div>
	{/if}
	{#if table || withTable}
		<div class="scroll">
			<table class="data">
				<caption class="visually-hidden">Every payment of the loan</caption>
				<thead>
					<tr>
						<th scope="col">Date</th>
						<th scope="col" class="amt">Paid</th>
						<th scope="col" class="amt">Principal</th>
						<th scope="col" class="amt">Interest</th>
						{#if hasEscrow}<th scope="col" class="amt">Escrow</th>{/if}
						{#if hasExtra}<th scope="col" class="amt">Extra</th>{/if}
					</tr>
				</thead>
				<tbody>
					{#each payments as p (p.on)}
						<tr>
							<th scope="row">
								{formatDate(p.on)}
								{#if p.estimated}<TagTip tag="Estimate">
										<span class="tag">Estimate</span>
									</TagTip>{/if}
							</th>
							<td class="amt">{exactDollars(p.paidCents)}</td>
							<td class="amt">{exactDollars(p.principalCents)}</td>
							<td class="amt">{exactDollars(p.interestCents)}</td>
							{#if hasEscrow}<td class="amt">{exactDollars(p.escrowCents)}</td>{/if}
							{#if hasExtra}<td class="amt">{exactDollars(p.extraCents)}</td>{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</div>

<style>
	p {
		margin: 0;
	}
	.chart {
		display: block;
		width: 100%;
		height: 160px;
		border-bottom: 1px solid var(--border);
		touch-action: pan-y;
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
	.estimated {
		opacity: 0.55;
	}
	.today {
		stroke: var(--text);
		stroke-width: 2px;
		vector-effect: non-scaling-stroke;
	}
	.active {
		fill: none;
		stroke: var(--text);
		stroke-width: 1px;
		vector-effect: non-scaling-stroke;
	}
	.axis {
		display: flex;
		justify-content: space-between;
		margin-top: var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.readout {
		min-height: var(--space-5);
		margin-top: var(--space-2);
		font-size: var(--text-sm);
	}
	.muted {
		color: var(--muted);
	}
	.legend {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-3);
		margin: 0;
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
	.swatch.now {
		width: 2px;
		background: var(--text);
	}
	.buttons {
		margin-top: var(--space-3);
	}
	.scroll {
		margin-top: var(--space-3);
		overflow-x: auto;
	}
	th[scope='row'] {
		font-weight: 400;
		text-align: left;
		white-space: nowrap;
	}
	thead th {
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	th[scope='row'] {
		font-weight: 400;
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
