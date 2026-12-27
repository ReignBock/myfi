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
	import Button from './Button.svelte';
	import TagTip from './TagTip.svelte';
	import HelpTip from './HelpTip.svelte';

	type ExpectedMatch = components['schemas']['ExpectedMatch'];
	type MatchUpdate = components['schemas']['MatchUpdateInput'];

	// A transaction's match to an expected transaction, on the account screen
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
		place,
		editable,
		onchanged
	}: {
		transactionId: number;
		name: string;
		/** The matched transaction's own description, from the bank. */
		charge: string;
		match: ExpectedMatch;
		place: MatchPlace;
		editable: boolean;
		onchanged: () => void | Promise<void>;
	} = $props();

	let busy = $state<'ack' | 'change' | 'keep' | 'undo' | null>(null);
	let error = $state('');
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
			error = problemText(e, 'The link could not be saved. Try again.');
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

	// Undo link removes the match: the expected transaction comes back.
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
			error = problemText(e, 'The link could not be undone. Try again.');
		} finally {
			busy = null;
		}
	}
</script>

<div class="match">
	<dl class="figures">
		<!-- What it is matched to, with Undo link beside it: the account screen
			names the expected transaction, step 3 the bank's charge. -->
		<div>
			<dt>Linked to</dt>
			<dd class="matched">
				{#if place === 'account'}
					<!-- The account screen tags the transaction's own line. -->
					{match.description}
				{:else}
					{charge}
					{#if match.automatic}<TagTip tag="Automatic">
							<span class="tag">Automatic</span>
						</TagTip>{/if}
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
		{#each matchFigures(match) as f (f.term)}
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
					{busy === 'change' ? 'Saving' : expectLabel(match)}
				</Button>
				<Button
					variant="secondary"
					needsConnection
					disabled={busy !== null}
					onclick={() => answerAmount('keep')}
				>
					{busy === 'keep' ? 'Saving' : keepLabel(match)}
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
		column-gap: var(--space-2);
	}
	.matched .tag {
		margin-left: 0;
	}
	.undo {
		display: inline-flex;
		align-items: center;
		margin-left: var(--space-2);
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
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		color: var(--attention);
	}
</style>
