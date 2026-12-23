<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { centsToInput } from '#lib/billForm.ts';
	import {
		payFormField,
		paySourceInput,
		scheduleLabels,
		type PaySourceForm
	} from '#lib/financeDayScreen.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	type PaySource = components['schemas']['PaySource'];
	type PaySchedule = components['schemas']['PaySchedule'];

	// Adds a pay source, or changes one. A pay source stays in its account,
	// so the account is chosen only when adding. Weekly and biweekly pay
	// count from the first pay date; monthly pay takes a day and twice a
	// month two days.
	let {
		source,
		cash,
		today,
		onsaved,
		oncancel
	}: {
		/** The pay source to change; left out to add one. */
		source?: PaySource;
		/** The panel's checking and savings accounts. */
		cash: { id: number; shownName: string }[];
		today: string;
		onsaved: () => Promise<void>;
		oncancel: () => void;
	} = $props();

	let form = $state<PaySourceForm>(
		untrack(() =>
			source
				? {
						accountId: source.accountId,
						name: source.name,
						amount: centsToInput(source.amountCents),
						schedule: source.schedule,
						day1: source.day1 != null ? String(source.day1) : '',
						day2: source.day2 != null ? String(source.day2) : '',
						startOn: source.startOn,
						stoppedOn: source.stoppedOn ?? ''
					}
				: {
						accountId: cash[0]?.id ?? null,
						name: '',
						amount: '',
						schedule: 'biweekly',
						day1: '',
						day2: '',
						startOn: today,
						stoppedOn: ''
					}
		)
	);
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);

	const schedules = Object.entries(scheduleLabels) as [PaySchedule, string][];

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const r = paySourceInput(form);
		if ('errors' in r) {
			errors = r.errors;
			return;
		}
		errors = {};
		busy = true;
		try {
			if (source) {
				await call(
					api.PUT('/pay-sources/{paySourceId}', {
						params: { path: { paySourceId: source.id } },
						body: r.input
					})
				);
			} else {
				await call(
					api.POST('/accounts/{accountId}/pay-sources', {
						params: { path: { accountId: r.accountId } },
						body: r.input
					})
				);
			}
			await onsaved();
		} catch (err) {
			const text = problemText(err, 'The pay could not be saved. Try again.');
			errors =
				err instanceof ApiError && err.status === 422
					? { [payFormField(err.problem.field)]: text }
					: { top: text };
		} finally {
			busy = false;
		}
	}
</script>

<form onsubmit={save} novalidate>
	{#if !source}
		<Field label="Arrives in" error={errors.accountId}>
			{#snippet input({ id, describedby, invalid })}
				<select
					{id}
					value={form.accountId != null ? String(form.accountId) : ''}
					onchange={(e) => (form.accountId = Number(e.currentTarget.value))}
					aria-describedby={describedby}
					aria-invalid={invalid}
				>
					{#each cash as a (a.id)}
						<option value={String(a.id)}>{a.shownName}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
	{/if}
	<Field label="Name" error={errors.name}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				maxlength="60"
				bind:value={form.name}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
	<Field label="Each payment" unit="$" error={errors.amount}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				inputmode="decimal"
				bind:value={form.amount}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
	<Field label="Schedule">
		{#snippet input({ id })}
			<select {id} bind:value={form.schedule}>
				{#each schedules as [value, label] (value)}
					<option {value}>{label}</option>
				{/each}
			</select>
		{/snippet}
	</Field>
	{#if form.schedule === 'monthly' || form.schedule === 'semimonthly'}
		<div class="row">
			<Field
				label={form.schedule === 'monthly' ? 'Day of the month' : 'First day'}
				error={errors.day1}
			>
				{#snippet input({ id, describedby, invalid })}
					<input
						{id}
						type="text"
						inputmode="numeric"
						bind:value={form.day1}
						aria-describedby={describedby}
						aria-invalid={invalid}
					/>
				{/snippet}
			</Field>
			{#if form.schedule === 'semimonthly'}
				<Field label="Second day" error={errors.day2}>
					{#snippet input({ id, describedby, invalid })}
						<input
							{id}
							type="text"
							inputmode="numeric"
							bind:value={form.day2}
							aria-describedby={describedby}
							aria-invalid={invalid}
						/>
					{/snippet}
				</Field>
			{/if}
		</div>
	{/if}
	<div class="row">
		<Field label="First pay date" error={errors.startOn}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="date"
					bind:value={form.startOn}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<Field label="First day without pay (optional)" error={errors.stoppedOn}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="date"
					bind:value={form.stoppedOn}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
	</div>
	{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
	<div class="buttons">
		<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
		<Button type="submit" needsConnection disabled={busy}>
			{busy ? 'Saving' : source ? 'Save pay' : 'Add pay'}
		</Button>
	</div>
</form>

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	p {
		margin: 0;
	}
	.row {
		display: grid;
		gap: var(--space-2);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (min-width: 768px) {
		.row {
			grid-template-columns: 1fr 1fr;
		}
	}
</style>
