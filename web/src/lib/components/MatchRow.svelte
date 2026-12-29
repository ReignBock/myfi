<script lang="ts">
	import { tick } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		answerFor,
		expectLabel,
		keepLabel,
		matchFigures,
		offerLead,
		showsUndo,
		type MatchPlace
	} from '#lib/expectedMatch.ts';
	import { undoLinkHelp } from '#lib/account.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import HelpTip from './HelpTip.svelte';
	import WordTag from './WordTag.svelte';

	type ExpectedMatch = components['schemas']['ExpectedMatch'];
	type MatchUpdate = components['schemas']['MatchUpdateInput'];

	// A transaction's match to a bill or an expected transaction, on the account screen
	// or in step 3: what it matched, the expected and actual
	// amounts and the difference, and the Automatic mark. With edit rights, one
	// answer while the difference waits: Expect or Keep for a repeating
	// expected transaction (which records Got it too), or Got it alone; in
	// step 3 Undo link beside it. Why an amount differs goes in the row's
	// comments. name is the transaction's description on the account screen
	// and the row's name in step 3, for screen readers. onchanged runs after
	// each change, to load the match again.
	let {
		transactionId,
		name,
		charge,
		match,
		currency = 'USD',
		href,
		place,
		editable,
		onchanged
	}: {
		transactionId: number;
		name: string;
		/** The matched transaction's own description, from the bank. */
		charge: string;
		match: ExpectedMatch;
		/** What the transaction's account is in. The finance day has US dollars only. */
		currency?: string;
		/** The bill it pays, for someone who can open it. */
		href?: string;
		place: MatchPlace;
		editable: boolean;
		onchanged: () => void | Promise<void>;
	} = $props();

	let busy = $state<'ack' | 'change' | 'keep' | 'undo' | null>(null);
	let error = $state('');
	const late = lateAnswers(() => name);
	let amounts = $state<HTMLElement>();
	const uid = $props.id();

	// The account screen has Undo link in the row's menu instead.
	const undo = $derived(showsUndo(match, place, editable));
	const undoHelp = $derived(undoLinkHelp({ description: charge, match, links: [] }, editable));
	const answer = $derived(answerFor(match, editable));
	const waiting = $derived(match.state === 'different');

	async function save(kind: 'ack' | 'change' | 'keep', body: MatchUpdate) {
		if (busy) return;
		busy = kind;
		error = '';
		try {
			await call(
				api.PATCH('/transactions/{transactionId}/match', {
					params: { path: { transactionId } },
					body
				})
			);
		} catch (e) {
			const unsaved = 'The link could not be saved. Try again.';
			if (!late.lost(e, unsaved)) error = problemText(e, unsaved);
			busy = null;
			return;
		}
		// Saved: a failed reload is the screen's to report, not a failed save.
		try {
			await onchanged();
		} finally {
			busy = null;
		}
		// The answer's buttons go away: the focus moves to the difference.
		await tick();
		amounts?.focus();
	}

	// Expect or Keep records Got it too, so one answer settles the match.
	function answerAmount(amount: 'change' | 'keep') {
		void save(amount, { acknowledge: match.state === 'different', amount });
	}

	// Undo link removes the match: what it paid is unpaid again.
	async function unlink() {
		if (busy) return;
		busy = 'undo';
		error = '';
		try {
			await call(
				api.DELETE('/transactions/{transactionId}/links', {
					params: { path: { transactionId } }
				})
			);
			await onchanged();
		} catch (e) {
			const kept = 'The link could not be undone. Try again.';
			if (!late.lost(e, kept)) error = problemText(e, kept);
		} finally {
			busy = null;
		}
	}
</script>

<div class="match">
	<dl class="figures">
		<!-- What it is matched to, with Undo link beside it: the account screen
			names what it paid, step 3 the bank's charge. -->
		<div>
			<dt>Linked to</dt>
			<dd class="matched">
				{#if place === 'account'}
					<!-- The account screen tags the transaction's own line. -->
					<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- the caller resolves it -->
					{#if href}<a {href}>{match.description}</a>{:else}{match.description}{/if}
				{:else}
					{charge}
					{#if match.automatic}<WordTag tag="Automatic" />{/if}
				{/if}
				{#if undo}
					<span class="undo">
						{#snippet undoButton(tip?: string)}
							<Button
								variant="quiet"
								needsConnection
								disabled={busy !== null}
								onclick={unlink}
								describedby={tip}
							>
								{#if busy === 'undo'}Undoing{:else}{@render named('Undo link')}{/if}
							</Button>
						{/snippet}
						{#if undoHelp}<HelpTip
								label="Undo link"
								parts={undoHelp}
								control={undoButton}
							/>{:else}{@render undoButton()}{/if}
					</span>
				{/if}
			</dd>
		</div>
		{#if place === 'account'}
			<div>
				<dt>Actual description</dt>
				<dd>{charge}</dd>
			</div>
		{/if}
		{#each matchFigures(match, currency) as f (f.term)}
			<div class={{ waiting: f.term === 'Difference' && waiting }}>
				<dt>{f.term}</dt>
				{#if f.term === 'Difference'}
					<dd tabindex="-1" bind:this={amounts}>
						{f.value}
					</dd>
				{:else}
					<dd>{f.value}</dd>
				{/if}
			</div>
		{/each}
	</dl>
	{#if answer === 'amount'}
		<div class="offer" role="group" aria-labelledby="{uid}-lead">
			<p id="{uid}-lead">{offerLead(match)}:</p>
			<div class="buttons">
				<Button
					variant="secondary"
					needsConnection
					disabled={busy !== null}
					onclick={() => answerAmount('change')}
				>
					{busy === 'change' ? 'Saving' : expectLabel(match, currency)}
				</Button>
				<Button
					variant="secondary"
					needsConnection
					disabled={busy !== null}
					onclick={() => answerAmount('keep')}
				>
					{busy === 'keep' ? 'Saving' : keepLabel(match, currency)}
				</Button>
			</div>
		</div>
	{/if}
	{#if answer === 'gotIt'}
		<div class="buttons">
			<Button
				variant="secondary"
				needsConnection
				disabled={busy !== null}
				onclick={() => save('ack', { acknowledge: true })}
			>
				{#if busy === 'ack'}Saving{:else}{@render named('Got it')}{/if}
			</Button>
		</div>
	{/if}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
</div>

<!-- A button's label, named for its row for screen readers. -->
{#snippet named(text: string)}
	<span aria-hidden="true">{text}</span>
	<span class="visually-hidden">{text} {name}</span>
{/snippet}

<style>
	.match,
	.offer {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	p {
		margin: 0;
		font-size: var(--text-sm);
	}
	/* Terms in one column, values in the next, lined up row to row. */
	.figures {
		display: grid;
		grid-template-columns: max-content 1fr;
		gap: var(--space-1) var(--space-4);
		margin: 0;
		font-size: var(--text-sm);
	}
	.figures > div {
		display: grid;
		grid-column: 1 / -1;
		grid-template-columns: subgrid;
		align-items: center;
	}
	.figures dt {
		color: var(--muted);
	}
	.figures dd {
		margin: 0;
		font-variant-numeric: tabular-nums;
	}
	/* A difference that waits for an answer. */
	.waiting dd {
		color: var(--attention);
		font-weight: 600;
	}
	.matched {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-1) var(--space-2);
	}
	.matched :global(.tag) {
		margin-left: 0;
	}
	/* The button's own side space stays out, so its words line up when they wrap. */
	.undo {
		display: inline-flex;
		align-items: center;
		margin-left: calc(-1 * var(--space-1));
	}
	/* On a phone a long name breaks, so the row stays on the screen. */
	@media (max-width: 1023px) {
		.match {
			overflow-wrap: anywhere;
		}
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		color: var(--attention);
	}
</style>
