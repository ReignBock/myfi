<script lang="ts">
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { formatDayTime } from '#lib/historyText.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	type Comment = components['schemas']['Comment'];

	// A transaction's comments, oldest first, and a field to add one. Anyone
	// who can see the account can comment, view rights included.
	let { transactionId, timeZone }: { transactionId: number; timeZone: string } = $props();

	let comments = $state<Comment[] | null>(null);
	let failure = $state<unknown>(null);
	let body = $state('');
	let error = $state('');
	let busy = $state(false);

	$effect(() => {
		void load(transactionId);
	});

	async function load(id: number) {
		comments = null;
		failure = null;
		try {
			comments = await call(
				api.GET('/transactions/{transactionId}/comments', {
					params: { path: { transactionId: id } }
				})
			);
		} catch (e) {
			failure = e;
		}
	}

	async function add(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		if (!body.trim()) {
			error = 'Write a comment first.';
			return;
		}
		busy = true;
		error = '';
		try {
			const c = await call(
				api.POST('/transactions/{transactionId}/comments', {
					params: { path: { transactionId } },
					body: { body }
				})
			);
			comments = [...(comments ?? []), c];
			body = '';
		} catch (err) {
			error = problemText(err, 'The comment could not be added. Try again.');
		} finally {
			busy = false;
		}
	}
</script>

<div class="comments">
	{#if failure}
		<LoadFailed
			text="The comments could not be loaded."
			error={failure}
			onretry={() => load(transactionId)}
		/>
	{:else if !comments}
		<div role="status" aria-label="Loading"><Skeleton /></div>
	{:else}
		{#if comments.length === 0}
			<p class="muted">No comments yet.</p>
		{/if}
		{#each comments as c (c.id)}
			<p>
				<strong>{c.person.name}</strong>
				{c.body}
				<span class="meta">{formatDayTime(c.at, timeZone)}</span>
			</p>
		{/each}
	{/if}
	<form onsubmit={add} novalidate>
		<Field label="Comment" {error}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					maxlength="500"
					bind:value={body}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<div>
			<Button type="submit" variant="secondary" needsConnection disabled={busy}>
				{busy ? 'Adding' : 'Add comment'}
			</Button>
		</div>
	</form>
</div>

<style>
	.comments,
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	p {
		margin: 0;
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
</style>
