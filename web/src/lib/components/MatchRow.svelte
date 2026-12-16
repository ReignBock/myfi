<script lang="ts">
	import { tick } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		amountQuestion,
		changeLabel,
		keepLabel,
		matchText,
		noteBody,
		showsUndo,
		type MatchPlace
	} from '#lib/expectedMatch.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	type ExpectedMatch = components['schemas']['ExpectedMatch'];
	type MatchUpdate = components['schemas']['MatchUpdateInput'];

	// A transaction's match to an expected transaction, on the account screen
	// or in step 3: both amounts, the difference, the Automatic mark and the
	// note. With edit rights: Got it while the difference waits, the offer to
	// change a repeating expected amount after it, the note, and Undo link
	// (step 3 shows it only beside Got it). name names the row for screen
	// readers. onchanged runs after each change, to load the match again.
	let {
		transactionId,
		name,
		match,
		place,
		editable,
		onchanged
	}: {
		transactionId: number;
		name: string;
		match: ExpectedMatch;
		place: MatchPlace;
		editable: boolean;
		onchanged: () => void | Promise<void>;
	} = $props();

	let busy = $state<'ack' | 'change' | 'keep' | 'note' | 'undo' | null>(null);
	let error = $state('');
	let offerNote = $state('');
	let noteOpen = $state(false);
	let noteText = $state('');
	let question = $state<HTMLElement>();
	let amounts = $state<HTMLElement>();
	const uid = $props.id();

	const undo = $derived(showsUndo(match, place, editable));
	const offer = $derived(editable && match.state === 'offer');
	const canNote = $derived(editable && place === 'account' && match.state !== 'offer');

	async function save(kind: 'ack' | 'change' | 'keep' | 'note', body: MatchUpdate) {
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
			error = problemText(e, 'The match could not be saved. Try again.');
			busy = null;
			return;
		}
		// Saved: a failed reload is the screen's to report, not a failed save.
		noteOpen = false;
		offerNote = '';
		try {
			await onchanged();
		} finally {
			busy = null;
		}
		if (kind === 'ack') {
			// After Got it, the offer if there is one, else the row's amounts.
			await tick();
			(question ?? amounts)?.focus();
		}
	}

	function answer(amount: 'change' | 'keep') {
		// An empty field keeps the note the match has.
		const note = noteBody(offerNote, undefined);
		void save(amount, note === undefined ? { amount } : { amount, note });
	}

	function saveNote(e: SubmitEvent) {
		e.preventDefault();
		const note = noteBody(noteText, match.note);
		if (note === undefined) {
			noteOpen = false;
			return;
		}
		void save('note', { note });
	}

	function openNote() {
		noteText = match.note ?? '';
		noteOpen = true;
		error = '';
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
			error = problemText(e, 'The match could not be undone. Try again.');
		} finally {
			busy = null;
		}
	}
</script>

<div class="match">
	{#if place === 'account'}
		<p>
			Expected transaction: {match.description}
			{#if match.automatic}<span class="tag">Automatic</span>{/if}
		</p>
		<p class="amounts" tabindex="-1" bind:this={amounts}>{matchText(match)}</p>
	{:else}
		<p class="amounts" tabindex="-1" bind:this={amounts}>
			<span>{matchText(match)}</span>
			{#if match.automatic}<span class="tag">Automatic</span>{/if}
		</p>
	{/if}
	{#if match.note && !noteOpen}<p class="note">Note: {match.note}</p>{/if}

	{#if offer}
		<div class="offer" role="group" aria-labelledby="{uid}-question">
			<p id="{uid}-question" tabindex="-1" bind:this={question}>
				{amountQuestion(match)}
			</p>
			<Field label="Note (optional)">
				{#snippet input({ id, describedby, invalid })}
					<input
						{id}
						type="text"
						maxlength="500"
						bind:value={offerNote}
						aria-describedby={describedby}
						aria-invalid={invalid}
					/>
				{/snippet}
			</Field>
			<div class="buttons">
				<Button
					variant="secondary"
					needsConnection
					disabled={busy !== null}
					onclick={() => answer('change')}
				>
					{busy === 'change' ? 'Saving' : changeLabel(match)}
				</Button>
				<Button
					variant="secondary"
					needsConnection
					disabled={busy !== null}
					onclick={() => answer('keep')}
				>
					{busy === 'keep' ? 'Saving' : keepLabel(match)}
				</Button>
			</div>
		</div>
	{/if}

	{#if noteOpen}
		<form onsubmit={saveNote} novalidate>
			<Field label="Note">
				{#snippet input({ id, describedby, invalid })}
					<input
						{id}
						type="text"
						maxlength="500"
						bind:value={noteText}
						aria-describedby={describedby}
						aria-invalid={invalid}
					/>
				{/snippet}
			</Field>
			<div class="buttons">
				<Button type="submit" variant="secondary" needsConnection disabled={busy !== null}>
					{busy === 'note' ? 'Saving' : 'Save note'}
				</Button>
				<Button variant="secondary" onclick={() => (noteOpen = false)}>Cancel</Button>
			</div>
		</form>
	{/if}

	{#if (editable && match.state === 'different') || undo || (canNote && !noteOpen)}
		<div class="buttons">
			{#if editable && match.state === 'different'}
				<Button
					variant="secondary"
					needsConnection
					disabled={busy !== null}
					onclick={() => save('ack', { acknowledge: true })}
				>
					{#if busy === 'ack'}Saving{:else}{@render named('Got it')}{/if}
				</Button>
			{/if}
			{#if canNote && !noteOpen}
				<Button variant="secondary" onclick={openNote}>
					{@render named(match.note ? 'Edit note' : 'Add a note')}
				</Button>
			{/if}
			{#if undo}
				<Button variant="secondary" needsConnection disabled={busy !== null} onclick={unlink}>
					{#if busy === 'undo'}Undoing{:else}{@render named('Undo link')}{/if}
				</Button>
			{/if}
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
	.offer,
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	p {
		margin: 0;
		font-size: var(--text-sm);
	}
	.amounts {
		font-weight: 600;
	}
	.note {
		color: var(--muted);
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
