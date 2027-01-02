<script lang="ts">
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import { showProblems } from '#lib/formProblems.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import PayoffAccountField from './PayoffAccountField.svelte';
	import Popup from './Popup.svelte';
	import Prompt from './Prompt.svelte';

	// A 0% promotion that waits for its payoff account: the prompt, and the popup with
	// only that choice. onsaved reloads the page, which takes the prompt away.
	let {
		accountId,
		promotionId,
		about,
		onsaved
	}: {
		accountId: number;
		/** For a promotion inside a card. */
		promotionId?: number;
		/** The promotion's name. */
		about: string;
		onsaved: () => Promise<void>;
	} = $props();

	let prompt = $state<Prompt>();
	let popup = $state<Popup>();
	let form = $state<HTMLFormElement>();
	// The field mounts again on each open, so it starts fresh.
	let open = $state(false);
	let value = $state('');
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);
	const late = lateAnswers(() => about);

	const showErrors = () => showProblems(form, errors, (p) => (errors = p));

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		errors = value === '' ? { account: 'Choose an account.' } : {};
		if (value === '') return void showErrors();
		busy = true;
		try {
			await call(
				api.PUT('/accounts/{accountId}/payoff-account', {
					params: { path: { accountId } },
					body: { promotionId, payoffAccountId: Number(value) }
				})
			);
			const moveFocus = prompt?.leaving();
			await onsaved();
			if (late.shown()) popup?.close();
			await moveFocus?.();
		} catch (err) {
			const unsaved = 'The payoff account could not be saved. Try again.';
			if (late.lost(err, unsaved, undefined, open)) return;
			const ofField = err instanceof ApiError && err.problem.field === 'payoffAccountId';
			errors = { [ofField ? 'account' : 'top']: problemText(err, unsaved) };
			void showErrors();
		} finally {
			busy = false;
		}
	}
</script>

<Prompt
	bind:this={prompt}
	text="Pick the savings account that pays this off"
	action="Pick an account"
	popup
	onclick={(e) => {
		value = '';
		errors = {};
		open = true;
		popup?.open(e.currentTarget as HTMLElement);
	}}
/>
<Popup bind:this={popup} label="Payoff account" onclose={() => (open = false)}>
	<div class="menu-body">
		<h2 class="popup-title">{about}</h2>
		{#if open}
			<form onsubmit={save} novalidate bind:this={form}>
				{#if errors.top}<p class="error" role="alert" data-problem tabindex="-1">
						{errors.top}
					</p>{/if}
				<PayoffAccountField bind:value error={errors.account} />
				<div class="buttons">
					<Button variant="secondary" disabled={busy} onclick={() => popup?.close()}>Cancel</Button>
					<Button type="submit" needsConnection disabled={busy}>
						{busy ? 'Saving' : 'Save payoff account'}
					</Button>
				</div>
			</form>
		{/if}
	</div>
</Popup>

<style>
	form {
		display: grid;
		gap: var(--space-3);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		margin: 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
