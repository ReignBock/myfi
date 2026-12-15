<script lang="ts">
	import { api, ApiError, call } from '#lib/api/client.ts';
	import { financeDaysError, nextFreeDay, ordinal, shortMonthNote } from '#lib/financeday.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	// The person's finance days: days of the month when they do their
	// finances. Each card or loan payment belongs to the last one before its
	// due date.

	let { onsaved }: { onsaved?: () => void } = $props();

	const uid = $props.id();
	const allDays = Array.from({ length: 31 }, (_, i) => i + 1);

	let days = $state<number[] | null>(null);
	let loadError = $state<unknown>(null);
	let saving = $state(false);
	let error = $state('');
	let saved = $state(false);

	const note = $derived(days ? shortMonthNote(days) : null);
	const free = $derived(days ? nextFreeDay(days) : null);

	$effect(() => {
		void load();
	});

	async function load() {
		loadError = null;
		try {
			days = (await call(api.GET('/me/finance-days'))).days;
		} catch (err) {
			loadError = err ?? new Error('Finance days could not be loaded');
		}
	}

	function changed() {
		error = '';
		saved = false;
	}

	function add() {
		if (!days || free === null) return;
		days.push(free);
		changed();
	}

	function remove(i: number) {
		days?.splice(i, 1);
		changed();
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!days) return;
		changed();
		const problem = financeDaysError(days);
		if (problem) {
			error = problem;
			return;
		}
		saving = true;
		try {
			const body = { days: [...days].sort((a, b) => a - b) };
			days = (await call(api.PUT('/me/finance-days', { body }))).days;
			saved = true;
			onsaved?.();
		} catch (err) {
			error =
				err instanceof ApiError && err.problem.detail
					? err.problem.detail
					: 'Finance days could not be saved. Try again.';
		} finally {
			saving = false;
		}
	}
</script>

<section aria-labelledby="{uid}-title">
	<h2 id="{uid}-title">Finance days</h2>
	<p class="muted">
		The days of the month when you do your finances. Each card or loan payment belongs to your last
		finance day before its due date.
	</p>
	{#if loadError}
		<LoadFailed text="Finance days could not be loaded." error={loadError} onretry={load} />
	{:else if !days}
		<div class="loading" role="status" aria-label="Loading">
			<Skeleton class="line" />
		</div>
	{:else}
		<form onsubmit={save}>
			{#if days.length === 0}
				<p>You have no finance days yet.</p>
			{/if}
			{#each days, i (i)}
				<div class="row">
					<Field label="Finance day {i + 1}">
						{#snippet input({ id, describedby, invalid })}
							<select
								{id}
								aria-describedby={describedby}
								aria-invalid={invalid}
								bind:value={days![i]}
								onchange={changed}
							>
								{#each allDays as d (d)}
									<option value={d}>{ordinal(d)}</option>
								{/each}
							</select>
						{/snippet}
					</Field>
					<Button variant="secondary" onclick={() => remove(i)}>
						<span aria-hidden="true">Remove</span>
						<span class="visually-hidden">Remove finance day {i + 1}</span>
					</Button>
				</div>
			{/each}
			{#if note}
				<p class="muted">{note}</p>
			{/if}
			{#if free !== null}
				<div><Button variant="secondary" onclick={add}>Add a finance day</Button></div>
			{/if}
			{#if error}
				<p class="error" role="alert">{error}</p>
			{/if}
			<div>
				<Button type="submit" needsConnection disabled={saving}>
					{saving ? 'Saving' : 'Save finance days'}
				</Button>
			</div>
			{#if saved}
				<p role="status">Finance days saved.</p>
			{/if}
		</form>
	{/if}
</section>

<style>
	section,
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	h2,
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.error {
		color: var(--attention);
	}
	.row {
		display: flex;
		align-items: flex-end;
		gap: var(--space-2);
	}
	.loading :global(.line) {
		height: var(--space-5);
	}
</style>
