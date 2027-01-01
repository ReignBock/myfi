<script lang="ts">
	import WordTag from './WordTag.svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { dueNote, paidAnotherWayHelp, sinceQuery, type HelpPart } from '#lib/account.ts';
	import { moneyUnit } from '#lib/bills.ts';
	import { centsToInput, parseDollars } from '#lib/money.ts';
	import { dueKey, dueStatus, formatMoney, overdueText } from '#lib/overview.ts';
	import { canMarkHandled, canUndoHandled, dueWhen } from '#lib/promoPlan.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import RowMenu from './RowMenu.svelte';
	import UndoPaidAnotherWay from './UndoPaidAnotherWay.svelte';
	import { dueToOpen } from '#lib/openDue.svelte.ts';
	import { tick } from 'svelte';

	type Due = components['schemas']['Due'];
	type Kind = components['schemas']['AccountKind'];

	// An account's amounts due as a table: when (a link to the transactions
	// since the one before), its note, the amount, and its status. A card's
	// coming payment can be planned; a past one marked paid another way, and
	// that taken back. The first two sit in the row's menu, Undo in its place, and
	// the plan form opens in a row under it. onchanged runs after a change, so the
	// page loads again.
	let {
		accountId,
		kind,
		currency,
		due,
		hasDetails,
		editable,
		today,
		onchanged
	}: {
		accountId: number;
		kind: Kind;
		/** The account's currency, such as USD. */
		currency: string;
		due: Due[];
		hasDetails: boolean;
		editable: boolean;
		today: string;
		onchanged: () => Promise<void>;
	} = $props();

	let planning = $state<string | null>(null);
	let planAmount = $state('');
	let planError = $state('');
	// busy and failed hold the item's dueKey: a card payment and a payoff can
	// fall on one day.
	let busy = $state<string | null>(null);
	let failed = $state<{ key: string; text: string } | null>(null);

	async function plan(e: SubmitEvent, d: Due) {
		e.preventDefault();
		if (busy) return;
		const r = parseDollars(planAmount);
		if ('error' in r) {
			planError = r.error;
			return;
		}
		planError = '';
		await act(dueKey(d), () =>
			call(
				api.PUT('/accounts/{accountId}/planned-payments/{dueOn}', {
					params: { path: { accountId, dueOn: d.dueOn } },
					body: { amountCents: r.cents }
				})
			)
		);
	}

	function clearPlan(d: Due) {
		return act(dueKey(d), () =>
			call(
				api.DELETE('/accounts/{accountId}/planned-payments/{dueOn}', {
					params: { path: { accountId, dueOn: d.dueOn } }
				})
			)
		);
	}

	// Marks an amount due Paid another way. A payoff is marked apart from the regular
	// payment on the same day.
	function markHandled(d: Due) {
		const params = {
			path: { accountId, dueOn: d.dueOn },
			query: d.payoff ? { payoff: true, promotionId: d.promotionId } : {}
		};
		return act(dueKey(d), () =>
			call(api.POST('/accounts/{accountId}/handled/{dueOn}', { params }))
		);
	}

	// Takes the mark back, or asks first when that moves a payment.
	let undoing = $state<UndoPaidAnotherWay>();
	let asked = '';

	function undo(d: Due, from: HTMLElement) {
		asked = dueKey(d);
		return act(asked, () => undoing!.undo({ ...d, accountId }, from));
	}

	const notChanged = 'The amount due could not be changed. Try again.';

	/** Runs a change of a row and loads the page again, unless fn returns false: it changed nothing. */
	async function act(key: string, fn: () => Promise<unknown>) {
		busy = key;
		failed = null;
		try {
			if ((await fn()) === false) return;
			planning = null;
			await onchanged();
		} catch (e) {
			failed = { key, text: problemText(e, notChanged) };
		} finally {
			busy = null;
		}
		await refocus(key);
	}

	/** The button that was pressed is gone when the row now offers another. */
	async function refocus(key: string) {
		await tick();
		if (document.activeElement === document.body)
			document.getElementById(`act-${key}`)?.querySelector('button')?.focus();
	}

	// A prompt's Review opens its row's menu: scrolled into view, then open.
	const menus: Record<string, RowMenu | undefined> = $state({});
	$effect(() => {
		const key = dueToOpen.key;
		const menu = key ? menus[key] : undefined;
		if (!key || !menu) return;
		dueToOpen.key = null;
		void tick().then(() => {
			document.getElementById(`due-${key}`)?.scrollIntoView({ block: 'center' });
			menu.show();
		});
	});

	function actions(d: Due) {
		if (!editable) return [];
		const items: {
			label: string;
			onclick: () => void;
			disabled?: boolean;
			needsConnection?: boolean;
			help?: HelpPart[];
		}[] = [];
		if (kind === 'card' && !d.payoff && !d.onFinanceDay && d.dueOn >= today)
			items.push({
				label: 'Plan a payment',
				onclick: () => {
					planning = dueKey(d);
					planAmount = d.plannedCents != null ? centsToInput(d.plannedCents) : '';
					planError = '';
				}
			});
		if (!d.handled && canMarkHandled(d, today))
			items.push({
				label: 'Paid another way',
				needsConnection: true,
				disabled: busy !== null,
				help: paidAnotherWayHelp(d.payoff ? 'payoff' : 'due'),
				onclick: () => void markHandled(d)
			});
		return items;
	}
</script>

{#if due.length === 0}
	<p class="muted">{hasDetails ? 'Nothing is due.' : 'Add the details to see amounts due.'}</p>
{:else}
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Due</th>
				<th scope="col" class="amt">Amount</th>
				<th scope="col">Status</th>
				<th scope="col" class="act"><span class="visually-hidden">Actions</span></th>
			</tr>
		</thead>
		<tbody>
			{#each due as d (dueKey(d))}
				{const note = $derived(dueNote(d, currency))}
				{const status = $derived(dueStatus(d, currency))}
				<tr id="due-{dueKey(d)}">
					<td class="desc">
						<a
							href="{resolve('/(app)/accounts/[id]', { id: String(accountId) })}{sinceQuery(
								d.sinceOn
							)}"
						>
							{dueWhen(d)}
						</a>{#if note}<span class="note">{note}</span>{/if}
					</td>
					<td class="amt">
						{#if d.predicted}<WordTag tag="Estimate" before />{/if}
						<span class="sum">
							{#if d.overdue}<span class="needs" aria-hidden="true">!</span>{/if}{formatMoney(
								d.amountCents,
								currency
							)}
						</span>
					</td>
					<td class={{ warn: d.overdue }}>
						{d.handled
							? 'Paid another way'
							: [
									d.overdue ? overdueText(d.overdueSince) : (status.text ?? status.word),
									status.paid
								]
									.filter(Boolean)
									.join(', ')}
					</td>
					<td class="act" id="act-{dueKey(d)}">
						{#if editable && canUndoHandled(d)}
							<Button
								variant="quiet"
								needsConnection
								disabled={busy !== null}
								onclick={(e) => undo(d, e.currentTarget as HTMLElement)}
							>
								Undo<span class="visually-hidden"> Paid another way, {dueWhen(d)}</span>
							</Button>
						{/if}
						<RowMenu
							bind:this={menus[dueKey(d)]}
							label={`Actions for ${dueWhen(d)}`}
							items={actions(d)}
						/>
					</td>
				</tr>
				{#if planning === dueKey(d) || failed?.key === dueKey(d)}
					<tr class="below">
						<td colspan="4">
							{#if planning === dueKey(d)}
								<form onsubmit={(e) => plan(e, d)} novalidate>
									<Field label="Planned payment" unit={moneyUnit(currency)} error={planError}>
										{#snippet input({ id, describedby, invalid })}
											<input
												{id}
												type="text"
												inputmode="decimal"
												bind:value={planAmount}
												aria-describedby={describedby}
												aria-invalid={invalid}
											/>
										{/snippet}
									</Field>
									<div class="buttons">
										<Button variant="secondary" onclick={() => (planning = null)}>Cancel</Button>
										{#if d.plannedCents != null}
											<Button
												variant="secondary"
												needsConnection
												disabled={busy !== null}
												onclick={() => clearPlan(d)}
											>
												Pay the full amount
											</Button>
										{/if}
										<Button type="submit" needsConnection disabled={busy !== null}>
											{busy === dueKey(d) ? 'Saving' : 'Save plan'}
										</Button>
									</div>
								</form>
							{/if}
							{#if failed?.key === dueKey(d)}<p class="error" role="alert">{failed.text}</p>{/if}
						</td>
					</tr>
				{/if}
			{/each}
		</tbody>
	</table>
{/if}

<UndoPaidAnotherWay
	bind:this={undoing}
	onundone={onchanged}
	onfailed={(e) => problemText(e, notChanged)}
	onclose={() => void refocus(asked)}
/>

<style>
	.muted {
		margin: 0;
		color: var(--muted);
	}
	.warn {
		color: var(--attention);
	}
	.sum {
		white-space: nowrap;
	}
	/* On a phone, or a small screen beside the sidebar, a tag goes above its amount,
	   so the row's menu stays on the screen. */
	@media (max-width: 1023px) {
		table .amt {
			white-space: normal;
		}
		.desc {
			overflow-wrap: anywhere;
		}
	}
	/* An overdue amount waits on the person: a red circle with a "!" before it. */
	.needs {
		display: inline-grid;
		place-items: center;
		width: 18px;
		height: 18px;
		margin-right: var(--space-2);
		border-radius: 50%;
		background: var(--needs);
		color: var(--on-needs);
		font-size: var(--text-xs);
		font-weight: 800;
		line-height: 1;
		vertical-align: middle;
	}
	tr.below > td {
		padding-top: 0;
	}
	tbody tr:has(+ tr.below) > td {
		border-bottom: none;
	}
	form {
		display: grid;
		gap: var(--space-3);
		max-width: 360px;
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		margin: var(--space-2) 0 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
