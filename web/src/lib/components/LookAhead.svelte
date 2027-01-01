<script lang="ts">
	import WordTag from './WordTag.svelte';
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
	import Popup from './Popup.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type LookAhead = components['schemas']['LookAhead'];

	// The look-ahead: the panel's cash for the next year, one point per
	// finance day, marking the lowest point. The panel's figures state the
	// lowest point. The select switches from all the panel's cash to one
	// account's line. openBalances opens the line's points as a table, each
	// with the items behind it. The chart is SVG with classes only: the Content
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

	const title = 'Balance at each finance day';
	let popup = $state<Popup>();
	// The day whose items show in the popup.
	let openOn = $state<string | null>(null);

	/** Opens the balances under the button that asked for them. */
	export function openBalances(e: MouseEvent) {
		popup?.open(e.currentTarget as HTMLElement);
	}

	function toggle(on: string) {
		openOn = openOn === on ? null : on;
	}

	function lineClick(e: MouseEvent, on: string) {
		if (!(e.target as Element).closest('button')) toggle(on);
	}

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
			{#each flags(shown) as f (f)}<WordTag tag={f} />{/each}
		{/if}
	</p>
</div>

<Popup bind:this={popup} label={title} wide onclose={() => (openOn = null)}>
	<div class="menu-body">
		<h2 class="popup-title">{title}</h2>
		<p class="muted">{choices.find((c) => c.value === choice)?.label}</p>
		<table class="data">
			<thead>
				<tr>
					<th scope="col">Date</th>
					<th scope="col" class="amt">Balance</th>
					<th scope="col" class="act"><span class="visually-hidden">Details</span></th>
				</tr>
			</thead>
			<tbody>
				{#each line.points as p (p.on)}
					{const isOpen = $derived(openOn === p.on)}
					<!-- The arrow button is the control; a click on the line does the same. -->
					<tr class={['line', { open: isOpen }]} onclick={(e) => lineClick(e, p.on)}>
						<td class="date">{formatDate(p.on)}</td>
						<td class="amt">
							{@render tags(p)}{formatCents(p.balanceCents)}
						</td>
						<td class="act">
							<button
								type="button"
								class="open-button"
								aria-expanded={isOpen}
								aria-label="Details for {formatDate(p.on)}"
								onclick={() => toggle(p.on)}
							>
								<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
									<path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="2" />
								</svg>
							</button>
						</td>
					</tr>
					{#if isOpen}
						{const items = $derived(pointItems(lookAhead, choice, p.on))}
						<tr class="under">
							<td colspan="3">
								{#if items.length === 0}
									<p class="muted">Nothing changes the balance before this day.</p>
								{:else}
									<ul class="items">
										{#each items as item, i (i)}
											<li>
												<span>
													{item.label}<span class="meta">{formatDate(item.on)}</span>
												</span>
												<span class="amount">
													{@render tags(item)}{formatCents(item.amountCents)}
												</span>
											</li>
										{/each}
									</ul>
								{/if}
							</td>
						</tr>
					{/if}
				{/each}
			</tbody>
		</table>
	</div>
</Popup>

{#snippet tags(v: { expected?: boolean; predicted?: boolean })}
	{#each flags(v) as f (f)}<WordTag tag={f} before />{/each}
{/snippet}

<style>
	p {
		margin: 0;
	}
	.lookahead {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		max-width: 560px;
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
		margin-left: var(--space-2);
		font-size: var(--text-xs);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.line {
		cursor: pointer;
	}
	.line.open > td {
		border-bottom-color: transparent;
		background: var(--surface2);
	}
	.under > td {
		padding-top: 0;
		background: var(--surface2);
	}
	.open-button {
		display: inline-grid;
		place-items: center;
		width: 44px;
		height: 44px;
		padding: 0;
		border: none;
		background: none;
		color: var(--muted);
		cursor: pointer;
	}
	.open-button:hover {
		color: var(--text);
	}
	.open-button[aria-expanded='true'] svg {
		transform: rotate(180deg);
	}
	.items li {
		display: flex;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-1) 0;
		font-size: var(--text-sm);
	}
	.items li > :first-child {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.amount {
		text-align: right;
		white-space: nowrap;
	}
	/* On a phone a tag goes above its amount, and on a narrow one the year goes
	   under the day. */
	@media (max-width: 767px) {
		table .amt,
		.amount {
			white-space: normal;
		}
	}
	@media (max-width: 389px) {
		table .date {
			white-space: normal;
		}
	}
</style>
