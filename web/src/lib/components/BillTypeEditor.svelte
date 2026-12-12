<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		billTypeForm,
		fieldErrors,
		maxName,
		toBillTypeInput,
		validateBillType,
		type BillTypeForm
	} from '#lib/groupSettings.ts';
	import { formatBp } from '#lib/money.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import PortionsEditor from './PortionsEditor.svelte';
	import Skeleton from './Skeleton.svelte';

	type BillType = components['schemas']['BillType'];
	type Person = components['schemas']['Person'];

	// The group's bill types: each with its default percentage per member. Add
	// and edit in one form below the list; archive after a confirm. Archived
	// types are read-only and listed in a closed disclosure. types holds the
	// loaded list for the page (null until it loads), so the recurring bills
	// can offer the active ones.
	let {
		groupId,
		members,
		types = $bindable(null)
	}: {
		groupId: number;
		members: Person[];
		types?: BillType[] | null;
	} = $props();

	const uid = $props.id();

	let failed = $state(false);
	// The form: null when closed; id null adds a type.
	let editing = $state<{ id: number | null; name: string } | null>(null);
	let form = $state<BillTypeForm>({ name: '', portions: [] });
	let errors = $state<Record<string, string>>({});
	let saving = $state(false);
	let formEl = $state<HTMLElement>();
	let opener: HTMLElement | null = null;

	let seq = 0;

	// A new member gets 0% in every type, so the list reloads when members change.
	const memberKey = $derived(members.map((m) => m.id).join(','));
	$effect(() => {
		const args = [groupId, memberKey] as const;
		untrack(() => {
			editing = null;
			void load(args[0]);
		});
	});

	async function load(id: number) {
		const s = ++seq;
		failed = false;
		try {
			const list = await call(
				api.GET('/groups/{groupId}/bill-types', { params: { path: { groupId: id } } })
			);
			if (s === seq) types = list;
		} catch {
			if (s === seq) failed = true;
		}
	}

	const active = $derived((types ?? []).filter((t) => !t.archived));
	const archived = $derived((types ?? []).filter((t) => t.archived));

	function nameOf(id: number): string {
		return members.find((m) => m.id === id)?.name ?? 'Former member';
	}

	function split(t: BillType): string {
		return t.portions.map((p) => `${nameOf(p.personId)} ${formatBp(p.bp)}`).join(', ');
	}

	async function open(e: MouseEvent, t: BillType | null) {
		opener = e.currentTarget as HTMLElement;
		editing = { id: t?.id ?? null, name: t?.name ?? '' };
		form = billTypeForm(t, members);
		errors = {};
		await tick();
		formEl?.querySelector<HTMLElement>('input')?.focus();
	}

	async function close() {
		editing = null;
		errors = {};
		await tick();
		if (opener?.isConnected) opener.focus();
	}

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (saving || !editing) return;
		errors = validateBillType(form);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		saving = true;
		const body = toBillTypeInput(form);
		try {
			if (editing.id == null) {
				await call(
					api.POST('/groups/{groupId}/bill-types', { params: { path: { groupId } }, body })
				);
			} else {
				await call(
					api.PUT('/groups/{groupId}/bill-types/{billTypeId}', {
						params: { path: { groupId, billTypeId: editing.id } },
						body
					})
				);
			}
			await load(groupId);
			await close();
		} catch (err) {
			if (err instanceof ApiError && err.status === 422) {
				errors = fieldErrors(err.problem);
			} else if (err instanceof ApiError && err.status === 409) {
				errors = { top: err.problem.detail ?? err.problem.title };
			} else {
				errors = { top: 'The bill type could not be saved. Try again.' };
			}
			void showErrors();
		} finally {
			saving = false;
		}
	}

	// Archive asks first, in a dialog.
	let dialog = $state<HTMLDialogElement>();
	let archiveOpener: HTMLElement | null = null;
	let target = $state<BillType | null>(null);
	let archiving = $state(false);
	let archiveError = $state('');

	async function askArchive(e: MouseEvent, t: BillType) {
		archiveOpener = e.currentTarget as HTMLElement;
		archiveError = '';
		target = t;
		await tick();
		dialog?.showModal();
	}

	function dialogClosed() {
		target = null;
		if (archiveOpener?.isConnected) archiveOpener.focus();
	}

	async function confirmArchive() {
		if (archiving || !target) return;
		archiving = true;
		archiveError = '';
		try {
			await call(
				api.POST('/groups/{groupId}/bill-types/{billTypeId}/archive', {
					params: { path: { groupId, billTypeId: target.id } }
				})
			);
			if (editing?.id === target.id) editing = null;
			await load(groupId);
			dialog?.close();
		} catch (err) {
			archiveError =
				err instanceof ApiError && err.status === 409
					? (err.problem.detail ?? err.problem.title)
					: 'The bill type could not be archived. Try again.';
		} finally {
			archiving = false;
		}
	}
</script>

<section id="bill-types" aria-labelledby="{uid}-title">
	<h2 id="{uid}-title">Bill types</h2>
	<p class="muted">
		Each bill type has a default percentage per member. New bills copy them. Bills already entered
		keep their own.
	</p>

	{#if failed}
		<p class="error" role="alert">Bill types could not be loaded.</p>
		<div><Button variant="secondary" onclick={() => load(groupId)}>Try again</Button></div>
	{:else if types === null}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="sk-row" />
			<Skeleton class="sk-row" />
		</div>
	{:else}
		{#if active.length === 0}
			<p class="muted">No bill types yet. Add one to start entering bills.</p>
		{:else}
			<ul class="list">
				{#each active as t (t.id)}
					<li>
						<div class="what">
							<span class="name">{t.name}</span>
							<span class="meta">{split(t)}</span>
						</div>
						<div class="row-actions">
							<Button variant="secondary" disabled={saving} onclick={(e) => open(e, t)}>
								<span aria-hidden="true">Edit</span>
								<span class="visually-hidden">Edit {t.name}</span>
							</Button>
							<Button variant="secondary" onclick={(e) => askArchive(e, t)}>
								<span aria-hidden="true">Archive</span>
								<span class="visually-hidden">Archive {t.name}</span>
							</Button>
						</div>
					</li>
				{/each}
			</ul>
		{/if}

		{#if editing}
			<form
				class="form"
				novalidate
				onsubmit={save}
				aria-busy={saving}
				aria-labelledby="{uid}-form-title"
				bind:this={formEl}
			>
				<h3 id="{uid}-form-title">
					{editing.id == null ? 'New bill type' : `Edit ${editing.name}`}
				</h3>
				{#if errors.top}
					<p class="top" role="alert" tabindex="-1">{errors.top}</p>
				{/if}
				<Field label="Name" error={errors.name}>
					{#snippet input({ id, describedby, invalid })}
						<input
							{id}
							type="text"
							autocomplete="off"
							maxlength={maxName}
							bind:value={form.name}
							aria-describedby={describedby}
							aria-invalid={invalid}
						/>
					{/snippet}
				</Field>
				<PortionsEditor {members} bind:portions={form.portions} {errors} legend="Percentages" />
				<div class="buttons">
					<Button variant="secondary" disabled={saving} onclick={close}>Cancel</Button>
					<Button type="submit" disabled={saving}>{saving ? 'Saving' : 'Save bill type'}</Button>
				</div>
			</form>
		{:else}
			<div><Button onclick={(e) => open(e, null)}>Add bill type</Button></div>
		{/if}

		{#if archived.length > 0}
			<details>
				<summary>Archived bill types ({archived.length})</summary>
				<p class="muted">Archived types stay on the bills that use them and cannot change.</p>
				<ul class="list">
					{#each archived as t (t.id)}
						<li>
							<div class="what">
								<span class="name">{t.name}</span>
								<span class="meta">{split(t)}</span>
							</div>
						</li>
					{/each}
				</ul>
			</details>
		{/if}
	{/if}
</section>

<dialog
	bind:this={dialog}
	aria-labelledby="{uid}-archive-title"
	onclose={dialogClosed}
	oncancel={(e) => {
		if (archiving) e.preventDefault();
	}}
>
	{#if target}
		<h2 id="{uid}-archive-title">Archive {target.name}?</h2>
		<p>
			Bills already entered keep this type. New bills and recurring bills cannot use it, and it
			cannot be changed or restored.
		</p>
		{#if archiveError}
			<p class="error" role="alert">{archiveError}</p>
		{/if}
		<div class="buttons">
			<Button variant="secondary" disabled={archiving} onclick={() => dialog?.close()}>
				Cancel
			</Button>
			<Button disabled={archiving} onclick={confirmArchive}>
				{archiving ? 'Archiving' : 'Archive'}
			</Button>
		</div>
	{/if}
</dialog>

<style>
	section,
	.form,
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	h3 {
		font-size: var(--text-sm);
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		font-size: var(--text-xs);
	}
	.error {
		color: var(--attention);
	}
	.top {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
	}
	.list {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.list li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2);
		padding-bottom: var(--space-2);
		border-bottom: 1px solid var(--border);
	}
	.what {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}
	.name {
		font-weight: 600;
	}
	.row-actions,
	.buttons {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
	}
	.form {
		padding: var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
	summary {
		padding: var(--space-2) 0;
		cursor: pointer;
	}
	details[open] > p {
		margin-bottom: var(--space-2);
	}
	.stack :global(.sk-row) {
		height: 44px;
	}
	dialog {
		width: min(400px, calc(100vw - 2 * var(--space-3)));
		padding: var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
	}
	dialog::backdrop {
		background: rgb(0 0 0 / 0.6);
	}
	dialog > p {
		margin-top: var(--space-3);
	}
	dialog .buttons {
		margin-top: var(--space-3);
	}
</style>
