<script lang="ts">
	import { formatDate } from '#lib/dates.svelte.ts';
	import { monthLabel } from '#lib/months.ts';
	import {
		maxCount,
		parseCount,
		viewHelp,
		viewNames,
		type Period,
		type ViewBy
	} from '#lib/transactionView.ts';
	import Button from './Button.svelte';
	import HelpTip from './HelpTip.svelte';

	// How the transactions are listed: a dropdown of Count, Month and Finance
	// Day, each saying what it does on hover, then what the choice needs. Count
	// has the number per page. Month and Finance Day have the one shown, an
	// arrow to each side, and Back to current away from it. The dropdown is a
	// popover, so the list's scrolling never clips it.
	let {
		by,
		options,
		count,
		period,
		onby,
		oncount,
		onperiod
	}: {
		by: ViewBy;
		options: ViewBy[];
		count: number;
		/** The month or finance day shown; null for Count, or until it is known. */
		period: Period | null;
		onby: (by: ViewBy) => void;
		oncount: (n: number) => void;
		/** Runs with the month or finance day to show, or null for the current one. */
		onperiod: (key: string | null) => void;
	} = $props();

	const uid = $props.id();
	let button = $state<HTMLButtonElement>();
	let menu = $state<HTMLElement>();
	let open = $state(false);
	let error = $state('');

	// Under the button, in page coordinates, so it scrolls with the page.
	function place() {
		if (!button || !menu) return;
		const r = button.getBoundingClientRect();
		menu.style.left = `${r.left + window.scrollX}px`;
		menu.style.top = `${r.bottom + window.scrollY + 4}px`;
	}

	function pick(v: ViewBy) {
		menu?.hidePopover();
		error = '';
		if (v !== by) onby(v);
	}

	function countChanged(e: Event) {
		const n = parseCount((e.currentTarget as HTMLInputElement).value);
		error = n === null ? `Enter a number from 1 to ${maxCount}.` : '';
		if (n !== null && n !== count) oncount(n);
	}

	const noun = $derived(by === 'month' ? 'month' : 'finance day');
</script>

<div class="view" role="group" aria-label="Transactions to show">
	<button
		type="button"
		class="choice"
		aria-label="Show by {viewNames[by]}"
		aria-expanded={open}
		popovertarget="{uid}-menu"
		bind:this={button}
	>
		{viewNames[by]}
		<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
			<path d="M6 9l6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" />
		</svg>
	</button>
	<ul
		id="{uid}-menu"
		class="menu"
		popover="auto"
		aria-label="Show by"
		bind:this={menu}
		onbeforetoggle={place}
		ontoggle={(e) => (open = e.newState === 'open')}
	>
		{#each options as v (v)}
			<li>
				<HelpTip label={viewNames[v]} parts={viewHelp[v]}>
					{#snippet control(tip)}
						<button
							type="button"
							class="option"
							aria-current={v === by ? 'true' : undefined}
							aria-describedby={tip}
							onclick={() => pick(v)}
						>
							{viewNames[v]}
						</button>
					{/snippet}
				</HelpTip>
			</li>
		{/each}
	</ul>

	{#if by === 'count'}
		<label class="count">
			<input
				type="text"
				inputmode="numeric"
				maxlength="3"
				value={count}
				aria-invalid={error ? 'true' : undefined}
				aria-describedby={error ? `${uid}-error` : undefined}
				onchange={countChanged}
			/>
			per page
		</label>
		{#if error}<p id="{uid}-error" class="error" role="alert">{error}</p>{/if}
	{:else if period}
		<div class="period">
			{@render arrow(`Earlier ${noun}`, period.earlier, 'M15 5l-7 7 7 7')}
			<span class="shown" aria-live="polite">
				{#if by === 'month'}{monthLabel(period.key)}{:else}{formatDate(period.since)} to {formatDate(
						period.until
					)}{/if}
			</span>
			{@render arrow(`Later ${noun}`, period.later, 'M9 5l7 7-7 7')}
		</div>
		{#if !period.current}
			<Button variant="quiet" onclick={() => onperiod(null)}>Back to current</Button>
		{/if}
	{/if}
</div>

{#snippet arrow(label: string, key: string, d: string)}
	<button type="button" class="menu-button" aria-label={label} onclick={() => onperiod(key)}>
		<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
			<path {d} fill="none" stroke="currentColor" stroke-width="2" />
		</svg>
	</button>
{/snippet}

<style>
	.view {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-3);
		font-size: var(--text-sm);
	}
	.choice {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		font: inherit;
		font-weight: 600;
		cursor: pointer;
	}
	.choice:hover {
		background: var(--surface2);
	}
	.menu {
		position: absolute;
		inset: auto;
		min-width: 200px;
		margin: 0;
		padding: var(--space-1);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		box-shadow: 0 8px 24px rgb(0 0 0 / 0.25);
		color: var(--text);
		list-style: none;
	}
	/* Each choice fills its row. */
	li,
	li :global(.help-tip),
	li :global(.control) {
		display: flex;
		flex: 1;
	}
	.option {
		flex: 1;
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: none;
		border-radius: var(--radius);
		background: transparent;
		color: var(--text);
		font: inherit;
		font-size: var(--text-sm);
		font-weight: 500;
		text-align: left;
		cursor: pointer;
	}
	.option:hover,
	.option:focus-visible {
		background: var(--surface2);
	}
	.option[aria-current='true'] {
		color: var(--accent);
		font-weight: 600;
	}
	.count {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		color: var(--muted);
	}
	.count input {
		width: 64px;
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		font: inherit;
		text-align: right;
	}
	.period {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
	}
	.shown {
		font-weight: 500;
		text-align: center;
	}
	.error {
		margin: 0;
	}
</style>
