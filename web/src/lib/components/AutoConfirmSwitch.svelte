<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { autoConfirmShown } from '#lib/suggestions.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';

	type AutoConfirm = components['schemas']['AutoConfirm'];

	// The person's own auto-confirm switch for a bill, or for a card,
	// loan or promotion. It shows only when it is on or offered, so it stays
	// after Not now on Suggestions. Turning it off is always allowed. A switch
	// the person cannot read, such as on an account they cannot edit, does not
	// show.

	// preload is the switch fetched ahead, so it shows at once; without it,
	// or when it failed, the switch asks itself.
	let {
		targetKind,
		targetId,
		about,
		noun,
		preload,
		onchanged
	}: {
		targetKind: 'bill' | 'account';
		targetId: number;
		/** The name of the bill or account, for what fails after the switch is gone. */
		about: string;
		noun: string;
		preload?: Promise<AutoConfirm>;
		/** Runs with the switch and its target after the person turned it on or off. */
		onchanged?: (sw: AutoConfirm, targetId: number) => void;
	} = $props();

	const uid = $props.id();

	let sw = $state<AutoConfirm | null>(null);
	const late = lateAnswers(() => about);
	let busy = $state(false);
	let error = $state('');

	$effect(() => {
		const kind = targetKind;
		const id = targetId;
		const early = preload;
		untrack(() => void load(kind, id, early));
	});

	async function load(kind: 'bill' | 'account', id: number, early?: Promise<AutoConfirm>) {
		if (early) {
			try {
				sw = await early;
				return;
			} catch {
				// Asked again below.
			}
		}
		try {
			sw = await call(
				api.GET('/auto-confirm/{targetKind}/{targetId}', {
					params: { path: { targetKind: kind, targetId: id } }
				})
			);
		} catch {
			sw = null;
		}
	}

	async function set(on: boolean) {
		if (busy) return;
		busy = true;
		error = '';
		const id = targetId;
		try {
			sw = await call(
				api.PUT('/auto-confirm/{targetKind}/{targetId}', {
					params: { path: { targetKind, targetId: id } },
					body: { on }
				})
			);
			onchanged?.(sw, id);
		} catch (e) {
			const unsaved = `Auto-confirm could not be turned ${on ? 'on' : 'off'}. Try again.`;
			if (!late.lost(e, unsaved)) error = problemText(e, unsaved);
		} finally {
			busy = false;
		}
	}
</script>

{#if sw && autoConfirmShown(sw)}
	<section aria-labelledby="{uid}-title">
		<h2 id="{uid}-title">Auto-confirm</h2>
		<p>
			{sw.on
				? `On. myFi links matching suggestions for ${noun} without asking you.`
				: `Off. Turn it on to link matching suggestions for ${noun} without asking you.`}
		</p>
		<div class="buttons">
			{#if sw.on}
				<Button variant="secondary" needsConnection disabled={busy} onclick={() => set(false)}>
					{busy ? 'Turning off' : 'Turn off'}
				</Button>
			{:else}
				<Button needsConnection disabled={busy} onclick={() => set(true)}>
					{busy ? 'Turning on' : 'Turn on'}
				</Button>
			{/if}
		</div>
		{#if error}<p class="error" role="alert">{error}</p>{/if}
	</section>
{/if}

<style>
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
		font-weight: 600;
	}
	p {
		margin: 0 0 var(--space-2);
	}
	.error {
		color: var(--attention);
	}
	.buttons {
		display: flex;
		gap: var(--space-2);
	}
</style>
