<script lang="ts">
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import { changesShown, withAccess, withChanges, type AiAccess } from '#lib/aiAccess.ts';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	// The person's two AI switches. Each change saves at once. The server
	// reads the switches on every AI request, so a change applies to the next
	// one.

	let { onsaved }: { onsaved?: () => void } = $props();

	const uid = $props.id();

	let current = $state<AiAccess | null>(null);
	let loadError = $state<unknown>(null);
	let saving = $state(false);
	let error = $state('');
	let accessInput = $state<HTMLInputElement | null>(null);

	$effect(() => {
		void load();
	});

	async function load() {
		loadError = null;
		try {
			current = await call(api.GET('/profile/ai-access'));
		} catch (err) {
			loadError = err ?? new Error('AI access could not be loaded');
		}
	}

	async function save(next: AiAccess, input: HTMLInputElement) {
		if (saving) return;
		saving = true;
		error = '';
		try {
			current = await call(api.PUT('/profile/ai-access', { body: next }));
			onsaved?.();
		} catch (err) {
			error = problemText(err, 'AI access could not be saved. Try again.');
			// The input shows what the person did. Put it back to what is saved.
			input.checked = input === accessInput ? current!.access : current!.changes;
		} finally {
			saving = false;
		}
	}
</script>

<section aria-labelledby="{uid}-title">
	<h2 id="{uid}-title">AI access</h2>
	{#if loadError}
		<LoadFailed text="AI access could not be loaded." error={loadError} onretry={load} />
	{:else if !current}
		<div class="loading" role="status" aria-label="Loading">
			<Skeleton class="line" />
		</div>
	{:else}
		<label>
			<input
				type="checkbox"
				role="switch"
				bind:this={accessInput}
				checked={current.access}
				disabled={saving}
				onchange={(e) => save(withAccess(current!, e.currentTarget.checked), e.currentTarget)}
			/>
			Allow AI access
		</label>
		<p class="muted">
			An AI app you connect can read what you can see in myFi. While this is off, myFi refuses it.
		</p>
		{#if changesShown(current)}
			<label>
				<input
					type="checkbox"
					role="switch"
					checked={current.changes}
					disabled={saving}
					onchange={(e) => save(withChanges(current!, e.currentTarget.checked), e.currentTarget)}
				/>
				Allow changes
			</label>
			<p class="muted">
				The AI app can also add and change things for you. Each change shows in history with an AI
				tag after your name.
			</p>
		{/if}
		{#if error}
			<p class="error" role="alert">{error}</p>
		{/if}
		<p><a href={resolve('/(app)/help/ai')}>How to connect an AI app</a></p>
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
	.loading :global(.line) {
		height: var(--space-5);
	}
</style>
