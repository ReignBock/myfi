<script lang="ts">
	import { api, call, problemText } from '#lib/api/client.ts';
	import {
		applyDateSettings,
		clocks,
		dateFormats,
		dateSettings,
		type Clock,
		type DateFormat,
		type DateSettings
	} from '#lib/dates.svelte.ts';

	// How the person sees dates and times. Each choice saves at once, on the
	// server, so it follows the person to every device. Every date and time in
	// the app changes with it.

	const uid = $props.id();

	const current = $derived(dateSettings());
	let saving = $state(false);
	let error = $state('');

	async function save(next: DateSettings, input: HTMLInputElement) {
		if (saving) return;
		saving = true;
		error = '';
		const before = current;
		try {
			const saved = await call(api.PUT('/profile/date-settings', { body: next }));
			applyDateSettings(saved);
		} catch (err) {
			error = problemText(err, 'The date settings could not be saved. Try again.');
			// The input shows what the person did. Put it back to what is saved.
			input.checked = false;
			applyDateSettings(before);
		} finally {
			saving = false;
		}
	}

	function pickFormat(dateFormat: DateFormat, input: HTMLInputElement) {
		void save({ dateFormat, clock: current.clock }, input);
	}

	function pickClock(clock: Clock, input: HTMLInputElement) {
		void save({ dateFormat: current.dateFormat, clock }, input);
	}
</script>

<section aria-labelledby="{uid}-title">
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
					checked={current.dateFormat === f.value}
					disabled={saving}
					onchange={(e) => pickFormat(f.value, e.currentTarget)}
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
					checked={current.clock === c.value}
					disabled={saving}
					onchange={(e) => pickClock(c.value, e.currentTarget)}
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
