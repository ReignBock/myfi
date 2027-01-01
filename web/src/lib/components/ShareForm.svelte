<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { online } from '#lib/offline.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	type Share = components['schemas']['Share'];
	type Person = components['schemas']['Person'];
	type Rights = 'view' | 'edit';

	// Who the account is shared with, for its owner only. View lets a person
	// read the account and comment; edit also lets them change it. Changing a
	// person's rights saves at once; Stop sharing removes them. preload is
	// the shares and people fetched with the account, so the form opens
	// filled; without it, or when it failed, the form asks itself.
	type Loaded = { shares: Share[]; people: Person[] };
	let {
		accountId,
		about,
		selfId,
		preload
	}: {
		accountId: number;
		/** The account's name, for what fails after the form is gone. */
		about: string;
		selfId: number | undefined;
		preload?: Promise<Loaded>;
	} = $props();

	let shares = $state<Share[] | null>(null);
	let people = $state<Person[]>([]);
	let failure = $state<unknown>(null);
	let personId = $state('');
	let rights = $state<Rights>('view');
	const late = lateAnswers(() => about);
	let busy = $state(false);
	let message = $state('');
	let error = $state('');

	$effect(() => {
		const id = accountId;
		const early = preload;
		untrack(() => void load(id, early));
	});

	async function load(id: number, early?: Promise<Loaded>) {
		failure = null;
		if (early) {
			try {
				({ shares, people } = await early);
				return;
			} catch {
				// Asked again below.
			}
		}
		try {
			const [s, p] = await Promise.all([
				call(api.GET('/accounts/{accountId}/shares', { params: { path: { accountId: id } } })),
				call(api.GET('/people'))
			]);
			shares = s;
			people = p;
		} catch (e) {
			failure = e;
		}
	}

	const choices = $derived(
		people.filter((p) => p.id !== selfId && !(shares ?? []).some((s) => s.personId === p.id))
	);

	async function put(id: number, r: Rights | 'none'): Promise<boolean> {
		busy = true;
		error = '';
		message = '';
		try {
			await call(
				api.PUT('/accounts/{accountId}/shares/{personId}', {
					params: { path: { accountId, personId: id } },
					body: { rights: r }
				})
			);
			shares = await call(
				api.GET('/accounts/{accountId}/shares', { params: { path: { accountId } } })
			);
			return true;
		} catch (e) {
			const unsaved = 'Sharing could not be changed. Try again.';
			if (!late.lost(e, unsaved)) error = problemText(e, unsaved);
			return false;
		} finally {
			busy = false;
		}
	}

	async function add(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const id = Number(personId);
		if (!id) {
			error = 'Choose a person.';
			return;
		}
		const name = people.find((p) => p.id === id)?.name ?? 'They';
		if (await put(id, rights)) {
			message = `${name} can now ${rights}.`;
			personId = '';
		}
	}

	// A refused change puts the select back to the saved rights.
	async function change(s: Share, select: HTMLSelectElement) {
		const r = select.value as Rights;
		if (await put(s.personId, r)) message = `${s.personName} can now ${r}.`;
		else select.value = s.rights;
	}

	async function stop(s: Share) {
		if (await put(s.personId, 'none')) message = `${s.personName} no longer sees this account.`;
	}
</script>

<section aria-labelledby="sharing-title">
	<h2 id="sharing-title">Sharing</h2>
	{#if failure}
		<LoadFailed
			text="Sharing could not be loaded."
			error={failure}
			onretry={() => load(accountId)}
		/>
	{:else if !shares}
		<div role="status" aria-label="Loading"><Skeleton /></div>
	{:else}
		{#if shares.length === 0}
			<p class="muted">Only you can see this account.</p>
		{:else}
			<ul>
				{#each shares as s (s.personId)}
					<li>
						<Field label="Rights for {s.personName}">
							{#snippet input({ id })}
								<select
									{id}
									value={s.rights}
									disabled={busy || !$online}
									onchange={(e) => change(s, e.currentTarget)}
								>
									<option value="view">View</option>
									<option value="edit">Edit</option>
								</select>
							{/snippet}
						</Field>
						<Button variant="secondary" needsConnection disabled={busy} onclick={() => stop(s)}>
							<span aria-hidden="true">Stop sharing</span>
							<span class="visually-hidden">Stop sharing with {s.personName}</span>
						</Button>
					</li>
				{/each}
			</ul>
		{/if}
		<form onsubmit={add} novalidate>
			<div class="row">
				<Field label="Person">
					{#snippet input({ id })}
						<select {id} bind:value={personId}>
							<option value="">Choose a person</option>
							{#each choices as p (p.id)}
								<option value={String(p.id)}>{p.name}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
				<Field label="Rights">
					{#snippet input({ id })}
						<select {id} bind:value={rights}>
							<option value="view">View</option>
							<option value="edit">Edit</option>
						</select>
					{/snippet}
				</Field>
			</div>
			<div>
				<Button type="submit" needsConnection disabled={busy}>Share</Button>
			</div>
		</form>
		{#if message}<p role="status">{message}</p>{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
	{/if}
</section>

<style>
	p {
		margin: 0 0 var(--space-2);
	}
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
		font-weight: 600;
	}
	.muted {
		color: var(--muted);
	}
	ul {
		margin: 0 0 var(--space-3);
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		gap: var(--space-2);
		padding: var(--space-2) 0;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.row {
		display: grid;
		gap: var(--space-2);
	}
	.error {
		color: var(--attention);
	}
	@media (min-width: 768px) {
		.row {
			grid-template-columns: 2fr 1fr;
		}
	}
</style>
