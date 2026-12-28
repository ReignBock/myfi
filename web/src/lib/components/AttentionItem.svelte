<script lang="ts">
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { attentionAction, attentionWords } from '#lib/attention.ts';
	import { formatDateTime } from '#lib/dates.svelte.ts';
	import { attentionHref } from '#lib/overview.ts';
	import { warningText } from '#lib/promoPlan.ts';
	import {
		rateWarningDate,
		rateWarningShowsUpdate,
		rateWarningText,
		shortfallText
	} from '#lib/savings.ts';
	import Button from './Button.svelte';
	import ButtonLink from './ButtonLink.svelte';
	import Facts from './Facts.svelte';
	import Prompt from './Prompt.svelte';
	import WordTag from './WordTag.svelte';

	type Attention = components['schemas']['Attention'];

	// One alert or warning with its button, which opens the exact place to
	// handle it. An ended promotion, the shortfall and a rate warning can be
	// dismissed, for the person who dismisses only. onchanged runs after
	// that, to read the list again.
	let {
		item,
		today,
		row = false,
		onchanged
	}: {
		item: Attention;
		/** Today in the person's zone, once known. */
		today?: string;
		/** A row of a list instead of a box of its own. */
		row?: boolean;
		onchanged: () => Promise<void> | void;
	} = $props();

	const href = $derived.by(() => {
		const t = attentionHref(item);
		if (t.to === 'profile') return resolve('/(app)/profile');
		if (t.to === 'finance-day') return `${resolve('/(app)/finance-day')}${t.query}`;
		if (t.to === 'splits') return `${resolve('/(app)/splits')}?${t.query}`;
		if (t.to === 'bill') return `${resolve('/(app)/bills/[id]', { id: String(t.id) })}${t.query}`;
		return `${resolve('/(app)/accounts/[id]', { id: String(t.id) })}${t.query ?? ''}`;
	});
	const promotion = $derived(item.promotionName ?? item.message);
	const dismissable = $derived(
		item.kind === 'shortfall' || item.kind === 'rate' || (item.kind === 'promotion' && item.ended)
	);
	const opens = $derived(
		item.kind === 'rate' ? rateWarningShowsUpdate(item) : item.kind !== 'promotion' || !item.ended
	);

	const words = $derived(attentionWords(item));
	const facts = $derived.by(() => {
		if (item.kind === 'rate') return [rateWarningDate(item)];
		if (item.kind === 'error' || item.kind === 'disconnected') return [formatDateTime(item.at)];
		return words.facts ?? [];
	});

	let busy = $state(false);
	let error = $state('');

	async function dismiss() {
		if (busy || item.accountId == null) return;
		busy = true;
		error = '';
		try {
			const path = { params: { path: { accountId: item.accountId } } };
			if (item.kind === 'shortfall') {
				await call(api.POST('/savings-coverage/dismiss'));
			} else if (item.kind === 'rate') {
				await call(
					api.POST('/accounts/{accountId}/rate-warning/dismiss', {
						...path,
						body: { transactionId: item.transactionId ?? 0 }
					})
				);
			} else {
				await call(
					api.POST('/accounts/{accountId}/promotion-warning/dismiss', {
						...path,
						body: item.promotionId != null ? { promotionId: item.promotionId } : {}
					})
				);
			}
			await onchanged();
		} catch (e) {
			error = problemText(e, 'The warning could not be dismissed. Try again.');
		} finally {
			busy = false;
		}
	}
</script>

<!-- eslint-disable svelte/no-navigation-without-resolve -- href is resolved above -->
<Prompt tone={item.level} {row}>
	{#snippet body()}
		<p>
			{#if item.kind === 'promotion'}
				<a {href}>
					<strong>
						{promotion}
					</strong>{#if item.accountName && item.accountName !== promotion}{` on ${item.accountName}`}{/if}
				</a>:
				{warningText(item, today)}
				{#if !item.amountUnknown && item.predicted}<WordTag tag="Estimate" />{/if}
			{:else if item.kind === 'shortfall'}
				{const text = $derived(shortfallText(item))}
				<a {href}>{text.first}</a>
				{#if item.predicted}<WordTag tag="Estimate" />{/if}
				{#if text.all}
					{text.all}
					{#if item.totalShortPredicted}<WordTag tag="Estimate" />{/if}
				{/if}
			{:else if item.kind === 'rate'}
				<a href={resolve('/(app)/accounts/[id]', { id: String(item.accountId) })}>
					<strong>{item.accountName}</strong>
				</a>:
				{rateWarningText(item)}
				<WordTag tag="Estimate" />
			{:else}
				{#if item.accountName}<a {href}><strong>{item.accountName}</strong></a>:{/if}
				{words.text}
				{#if item.predicted}<WordTag tag="Estimate" />{/if}
			{/if}
		</p>
		{#if facts.length > 0}<Facts {facts} block />{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
	{/snippet}
	{#snippet actions()}
		{#if opens}
			<ButtonLink variant="secondary" {href}>
				{item.kind === 'rate' ? 'Update the rate' : attentionAction(item)}
			</ButtonLink>
		{/if}
		{#if dismissable}
			<Button variant="secondary" needsConnection disabled={busy} onclick={dismiss}>
				{busy ? 'Dismissing' : 'Dismiss'}
			</Button>
		{/if}
	{/snippet}
</Prompt>

<!-- eslint-enable svelte/no-navigation-without-resolve -->

<style>
	p {
		margin: 0;
	}
	.error {
		margin-top: var(--space-1);
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
