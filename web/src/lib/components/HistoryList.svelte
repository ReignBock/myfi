<script lang="ts">
	import { SvelteSet } from 'svelte/reactivity';
	import { resolve } from '$app/paths';
	import { formatTime } from '#lib/dates.svelte.ts';
	import {
		byDay,
		type HistoryLink,
		type FieldChange,
		type HistoryAction,
		type HistoryRow
	} from '#lib/historyText.ts';
	import { entryQuery } from '#lib/splitEntry.ts';
	import { tagHelp } from '#lib/tagHelp.ts';
	import HelpTip from './HelpTip.svelte';

	// Recorded changes under the day they were made on, one line each: the
	// time, what was done, to what, the change, and who made it. A single
	// change shows on the line with its old and new value. A line with several
	// opens a table of them. The columns fold into two lines where the list is
	// narrow: on a phone, and in a popup.
	let {
		rows,
		links,
		places = false
	}: {
		rows: HistoryRow[];
		/** What each row's name opens, by the row's key. */
		links?: ReadonlyMap<string, HistoryLink>;
		/** Show the group, account or panel of each change. */
		places?: boolean;
	} = $props();

	function hrefOf(l: HistoryLink): string {
		if ('billId' in l)
			return `${resolve('/(app)/bills/[id]', { id: String(l.billId) })}${l.due ? `?due=${l.due}` : ''}`;
		if ('accountId' in l)
			return `${resolve('/(app)/accounts/[id]', { id: String(l.accountId) })}?transaction=${l.transactionId}`;
		return resolve(`/(app)/splits?${entryQuery(l.groupId, l.entryId, l.month)}`);
	}

	const days = $derived(byDay(rows));
	const open = new SvelteSet<string>();

	const tones: Record<HistoryAction, string> = {
		Added: 'green',
		Paid: 'green',
		Changed: 'blue',
		Removed: 'red',
		Linked: 'teal',
		Confirmed: 'teal',
		Unlinked: 'orange',
		Rejected: 'orange',
		Reopened: 'orange',
		Settled: 'violet',
		Shared: 'violet',
		Commented: 'cyan'
	};

	function toggle(row: HistoryRow) {
		if (!open.delete(row.key)) open.add(row.key);
	}

	// A click anywhere on a line that opens opens it, except on its link, its
	// buttons, or text being selected.
	function lineClick(e: MouseEvent, row: HistoryRow) {
		if ((e.target as HTMLElement).closest('a, button, [popover]')) return;
		if (window.getSelection()?.toString()) return;
		toggle(row);
	}
</script>

{#snippet value(c: FieldChange, whole: boolean)}
	{#if c.from === null && c.to === null}
		changed
	{:else if whole || c.from === null}
		<strong>{c.to}</strong>
	{:else}
		<span class="old"><span class="visually-hidden">from</span> {c.from}</span>
		<svg class="to" viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
			<path d="M2 8h11M9 4l4 4-4 4" fill="none" stroke="currentColor" stroke-width="1.5" />
		</svg>
		<span class="visually-hidden">to</span>
		<strong>{c.to ?? 'None'}</strong>
	{/if}
{/snippet}

<div class={['history', { places }]}>
	{#each days as d (d.day)}
		<section>
			<h3>{d.day}</h3>
			<ul>
				{#each d.rows as row (row.key)}
					{const several = $derived(row.changes.length > 1)}
					{const first = $derived(row.changes[0])}
					{const link = $derived(links?.get(row.key))}
					{const isOpen = $derived(several && open.has(row.key))}
					<li class={{ open: isOpen }}>
						<!-- The arrow button does the same from the keyboard. -->
						<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
						<div
							class={['line', { several }]}
							onclick={several ? (e) => lineClick(e, row) : undefined}
						>
							<time datetime={row.at}>{formatTime(row.at)}</time>
							<span class="action"><span class="tag {tones[row.action]}">{row.action}</span></span>
							<span class="what">
								<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- hrefOf resolves it -->
								{#if link}<a href={hrefOf(link)}>{row.what}</a>{:else}<span class="name">
										{row.what}
									</span>{/if}
								{#if row.kind}<span class="kind">{row.kind}</span>{/if}
							</span>
							<span class="change">
								{#if first && (!several || row.values)}
									{#if first.field !== row.what}<span class="field">{first.field}</span>{/if}
									{@render value(first, row.values ?? false)}
									{#if several}
										<span class="more">and {row.changes.length - 1} more</span>
									{/if}
								{:else if several}
									{row.changes.length} changes
								{/if}
							</span>
							{#if places}<span class="place">{row.place}</span>{/if}
							<span class="who">
								{row.who}
								{#if row.ai}
									<span class="tag cyan">
										<HelpTip label="AI" parts={tagHelp('AI') ?? []}>AI</HelpTip>
									</span>
								{/if}
							</span>
							{#if several}
								<button
									type="button"
									aria-expanded={isOpen}
									aria-controls="history-{row.key}"
									aria-label="Details for {row.action} {row.what}, {formatTime(row.at)}"
									onclick={() => toggle(row)}
								>
									<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
										<path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="2" />
									</svg>
								</button>
							{/if}
						</div>
						{#if isOpen}
							<div class="below" id="history-{row.key}">
								<table>
									<thead class={{ 'visually-hidden': row.values }}>
										<tr>
											<th scope="col">Field</th>
											{#if row.values}
												<th scope="col">Value</th>
											{:else}
												<th scope="col">Before</th>
												<th scope="col">After</th>
											{/if}
										</tr>
									</thead>
									<tbody>
										{#each row.changes as c, i (i)}
											<tr>
												<th scope="row">{c.field}</th>
												{#if row.values}
													<td>{c.to}</td>
												{:else if c.from === null && c.to === null}
													<td colspan="2">Changed</td>
												{:else}
													<td class="old">{c.from ?? 'None'}</td>
													<td><strong>{c.to ?? 'None'}</strong></td>
												{/if}
											</tr>
										{/each}
									</tbody>
								</table>
							</div>
						{/if}
					</li>
				{/each}
			</ul>
		</section>
	{/each}
</div>

<style>
	.history {
		container-type: inline-size;
		font-size: var(--text-sm);
	}
	section + section {
		margin-top: var(--space-4);
	}
	h3 {
		margin: 0;
		padding: var(--space-2) var(--space-3);
		border-bottom: 1px solid var(--border);
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		border-bottom: 1px solid var(--border);
	}
	/* Fixed columns, so the lines of every day line up. */
	.line {
		display: grid;
		grid-template-columns: 72px 96px minmax(0, 5fr) minmax(0, 6fr) minmax(0, 2fr) 36px;
		align-items: center;
		column-gap: var(--space-3);
		min-height: 44px;
		padding: var(--space-1) var(--space-3);
	}
	.places .line {
		grid-template-columns:
			72px 96px minmax(0, 5fr) minmax(0, 6fr) minmax(0, 3fr) minmax(0, 2fr)
			36px;
	}
	.line.several {
		cursor: pointer;
	}
	.line:hover,
	li.open {
		background: var(--surface2);
	}
	time {
		color: var(--muted);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}
	.what,
	.change,
	.place,
	.who {
		overflow-wrap: anywhere;
	}
	.name,
	a {
		color: var(--text);
		font-weight: 500;
	}
	a {
		text-decoration: none;
	}
	a:hover {
		text-decoration: underline;
	}
	.kind {
		margin-left: var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.change {
		font-variant-numeric: tabular-nums;
	}
	.field,
	.old,
	.more,
	.to,
	.place,
	.who {
		color: var(--muted);
	}
	.field::after {
		content: ':';
	}
	.to {
		margin: 0 var(--space-1);
		vertical-align: middle;
	}
	strong {
		font-weight: 600;
	}
	.tag {
		--c: var(--tag-synced);
		display: inline-block;
		padding: 0 var(--space-2);
		border-radius: 999px;
		background: color-mix(in srgb, var(--c) 16%, var(--surface));
		color: var(--c);
		font-size: var(--text-xs);
		font-weight: 600;
		line-height: 1.6;
		white-space: nowrap;
	}
	.tag.green {
		--c: var(--tag-kind);
	}
	.tag.red {
		--c: var(--needs);
	}
	.tag.teal {
		--c: var(--tag-manual);
	}
	.tag.orange {
		--c: var(--tag-currency);
	}
	.tag.violet {
		--c: var(--tag-shared);
	}
	.tag.cyan {
		--c: var(--tag-hidden);
	}
	button {
		display: inline-grid;
		grid-column: -2;
		place-items: center;
		width: 36px;
		height: 36px;
		padding: 0;
		border: none;
		border-radius: var(--radius);
		background: none;
		color: var(--muted);
		cursor: pointer;
	}
	button:hover {
		color: var(--text);
	}
	button svg {
		transition: transform 150ms ease-out;
	}
	button[aria-expanded='true'] svg {
		transform: rotate(180deg);
	}
	/* The table starts under the names. */
	.below {
		padding: 0 var(--space-3) var(--space-3) calc(72px + 96px + 3 * var(--space-3));
	}
	table {
		border-collapse: collapse;
	}
	th,
	td {
		padding: var(--space-1) var(--space-4) var(--space-1) 0;
		text-align: left;
		vertical-align: top;
		overflow-wrap: anywhere;
	}
	th {
		color: var(--muted);
		font-weight: 400;
	}
	thead th {
		font-size: var(--text-xs);
		font-weight: 600;
	}
	/* Narrow: the name and its change, then the time, the place and who. */
	@container (max-width: 760px) {
		h3 {
			padding-inline: var(--space-2);
		}
		.line,
		.places .line {
			display: flex;
			position: relative;
			flex-wrap: wrap;
			gap: 0 var(--space-2);
			padding: var(--space-2) 44px var(--space-2) var(--space-2);
		}
		.action {
			order: 1;
		}
		.what {
			order: 2;
		}
		.change {
			order: 3;
		}
		/* An empty full-width item starts the second line. */
		.line::after {
			order: 4;
			flex-basis: 100%;
			height: 0;
			content: '';
		}
		time {
			order: 5;
		}
		.place {
			order: 6;
		}
		.who {
			order: 7;
		}
		time,
		.place,
		.who {
			font-size: var(--text-xs);
		}
		button {
			position: absolute;
			top: var(--space-1);
			right: var(--space-1);
		}
		.below {
			padding: 0 var(--space-2) var(--space-3);
		}
	}
	/* The smallest phones: before and after need the room to keep a word whole. */
	@container (max-width: 320px) {
		th,
		td {
			padding-right: var(--space-2);
		}
		td:last-child {
			padding-right: 0;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		button svg {
			transition: none;
		}
	}
</style>
