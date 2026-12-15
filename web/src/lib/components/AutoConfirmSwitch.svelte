<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { autoConfirmShown } from '#lib/suggestions.ts';
	import Button from './Button.svelte';
	import Card from './Card.svelte';

	type AutoConfirm = components['schemas']['AutoConfirm'];

	// The person's own auto-confirm switch for a recurring bill, or for a card,
	// loan or promotion. It shows only when it is on or offered, so it stays
	// after Not now on Suggestions. Turning it off is always allowed. A switch
	// the person cannot read, such as on an account they cannot edit, does not
	// show.

	let {
		targetKind,
		targetId,
		noun
	}: { targetKind: 'recurring' | 'account'; targetId: number; noun: string } = $props();

	const uid = $props.id();

	let sw = $state<AutoConfirm | null>(null);
	let busy = $state(false);
	let error = $state('');

	$effect(() => {
		const kind = targetKind;
		const id = targetId;
		untrack(() => void load(kind, id));
	});

	async function load(kind: 'recurring' | 'account', id: number) {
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
		try {
			sw = await call(
				api.PUT('/auto-confirm/{targetKind}/{targetId}', {
					params: { path: { targetKind, targetId } },
					body: { on }
				})
			);
		} catch (e) {
			error = problemText(
				e,
				on
					? 'Auto-confirm could not be turned on. Try again.'
					: 'Auto-confirm could not be turned off. Try again.'
			);
		} finally {
			busy = false;
		}
	}
</script>

{#if sw && autoConfirmShown(sw)}
	<section aria-labelledby="{uid}-title">
		<Card>
			<h2 id="{uid}-title">Auto-confirm</h2>
			<p>
				{sw.on
					? `On. myFi links matching suggestions for ${noun} without asking you.`
					: `Off. Turn it on to link matching suggestions for ${noun} without asking you.`}
			</p>
			<p class="muted">This switch is yours alone.</p>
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
		</Card>
	</section>
{/if}

<style>
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
	}
	p {
		margin: 0 0 var(--space-2);
	}
	.muted {
		color: var(--muted);
	}
	.error {
		color: var(--attention);
	}
	.buttons {
		display: flex;
		gap: var(--space-2);
	}
</style>
