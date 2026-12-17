<script lang="ts">
	import { api, call, problemText } from '#lib/api/client.ts';
	import {
		applyDateSettings,
		clocks,
		dateFormats,
		dateSettings,
		type DateSettings
	} from '#lib/dates.svelte.ts';

	// How the person sees dates and times. Each choice saves at once, on the
	// server, so it follows the person to every device. Every date and time in
	// the app changes with it.
	//
	// The radios stay enabled while a save runs, so arrow keys keep moving
	// through a group. A pick made during a save waits, and the newest one is
	// saved when the running save ends: the last pick wins.

	const uid = $props.id();

	const saved = $derived(dateSettings());
	// The pick not saved yet, or null. The radios show it until it is saved.
	let wanted = $state<DateSettings | null>(null);
	const shown = $derived(wanted ?? saved);
	let saving = $state(false);
	let error = $state('');

	const same = (a: DateSettings, b: DateSettings) =>
		a.dateFormat === b.dateFormat && a.clock === b.clock;

	function pick(next: DateSettings) {
		wanted = next;
		error = '';
		void flush();
	}

	async function flush() {
		if (saving) return;
		saving = true;
		try {
			while (wanted && !same(wanted, saved)) {
				const body = wanted;
				try {
					applyDateSettings(await call(api.PUT('/profile/date-settings', { body })));
				} catch (err) {
					error = problemText(err, 'The date settings could not be saved. Try again.');
					// Show what is saved again: its radios are checked once more.
					wanted = null;
					return;
				}
				if (wanted && same(wanted, body)) wanted = null;
			}
			wanted = null;
		} finally {
			saving = false;
		}
	}
</script>

<section aria-labelledby="{uid}-title" aria-busy={saving}>
	<h2 id="{uid}-title">Dates and times</h2>
	<p class="muted">How every screen shows dates and times, on each of your devices.</p>
	<fieldset>
		<legend>Date format</legend>
		{#each dateFormats as f (f.value)}
			<label>
				<input
					type="radio"
					name="{uid}-format"
					value={f.value}
					checked={shown.dateFormat === f.value}
					onchange={() => pick({ dateFormat: f.value, clock: shown.clock })}
				/>
				{f.label}
			</label>
		{/each}
	</fieldset>
	<fieldset>
		<legend>Clock</legend>
		{#each clocks as c (c.value)}
			<label>
				<input
					type="radio"
					name="{uid}-clock"
					value={c.value}
					checked={shown.clock === c.value}
					onchange={() => pick({ dateFormat: shown.dateFormat, clock: c.value })}
				/>
				{c.label}
			</label>
		{/each}
	</fieldset>
	{#if error}
		<p class="error" role="alert">{error}</p>
	{/if}
</section>

<style>
	section {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	h2,
	p {
		margin: 0;
	}
	fieldset {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		margin: 0;
		padding: 0;
		border: 0;
	}
	legend {
		margin-bottom: var(--space-1);
		padding: 0;
		font-weight: 600;
	}
	label {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 44px;
	}
	.muted {
		color: var(--muted);
	}
	.error {
		color: var(--attention);
	}
</style>
