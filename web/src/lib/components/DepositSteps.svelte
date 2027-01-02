<script lang="ts">
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { depositStepsHelp } from '#lib/help.ts';
	import { accountHref } from '#lib/hrefs.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { depositStep } from '#lib/savingsDeposit.ts';
	import Button from './Button.svelte';
	import Facts from './Facts.svelte';
	import Section from './Section.svelte';

	type DepositStep = components['schemas']['DepositStep'];

	// The person's own Savings deposits on a finance day. Done ticks one for the
	// period and Undo takes the tick back, both at once. A deposit that arrived says
	// so and has neither. Only the current finance day has the buttons. onchanged reloads the
	// finance day.
	let {
		id,
		steps,
		current,
		onchanged
	}: {
		id: string;
		steps: DepositStep[];
		current: boolean;
		onchanged: () => Promise<void>;
	} = $props();

	let busy = $state<number | null>(null);
	let error = $state<{ accountId: number; text: string } | null>(null);
	const late = lateAnswers();

	async function tickStep(s: DepositStep) {
		if (busy !== null) return;
		busy = s.accountId;
		error = null;
		try {
			await call(
				api.PUT('/accounts/{accountId}/savings-deposit/done', {
					params: { path: { accountId: s.accountId } },
					body: { done: !s.ticked }
				})
			);
			await onchanged();
		} catch (e) {
			const unsaved = 'The Savings deposit could not be changed. Try again.';
			if (!late.lost(e, unsaved, s.accountName))
				error = { accountId: s.accountId, text: problemText(e, unsaved) };
		} finally {
			busy = null;
		}
	}
</script>

<Section title="Savings deposits" {id} help={depositStepsHelp}>
	<table class="data">
		<thead class="visually-hidden">
			<tr>
				<th scope="col">Deposit</th>
				{#if current}<th scope="col">Actions</th>{/if}
			</tr>
		</thead>
		<tbody>
			{#each steps as s (s.accountId)}
				{const words = $derived(depositStep(s))}
				<tr>
					<td class="desc">
						{words.lead}
						<a href={accountHref(s.accountId)}>{s.accountName}</a><span class="note">
							<Facts facts={words.facts} />
						</span>
						{#if error?.accountId === s.accountId}
							<p class="error" role="alert">{error.text}</p>
						{/if}
					</td>
					{#if current}
						<td class="act">
							{#if !s.arrived && (s.ticked || !s.done)}
								<Button
									variant="secondary"
									needsConnection
									disabled={busy !== null}
									onclick={() => tickStep(s)}
								>
									{#if busy === s.accountId}
										{s.ticked ? 'Undoing' : 'Saving'}
									{:else}
										<span aria-hidden="true">{s.ticked ? 'Undo' : 'Done'}</span>
										<span class="visually-hidden">
											{s.ticked ? 'Undo' : 'Done'}, {s.accountName}
										</span>
									{/if}
								</Button>
							{/if}
						</td>
					{/if}
				</tr>
			{/each}
		</tbody>
	</table>
</Section>

<style>
	.error {
		margin: var(--space-2) 0 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
	/* A row with no button is as tall as its neighbours. */
	td {
		height: 60px;
	}
	td.act {
		white-space: nowrap;
	}
	@media (max-width: 1023px) {
		.desc {
			overflow-wrap: anywhere;
		}
	}
</style>
