<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { payoffAccountHelp } from '#lib/help.ts';
	import { payoffChoices } from '#lib/savingsDeposit.ts';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';

	type Account = components['schemas']['Account'];
	type PayoffAccount = components['schemas']['PayoffAccount'];

	// The savings account that pays off a 0% promotion, in a form. It loads the
	// accounts to choose from: the US dollar savings accounts the person sees that are
	// not hidden, and the current one. value is the chosen account's ID as the select holds it, '' for none.
	let {
		value = $bindable(),
		current,
		inline = false,
		error
	}: {
		value: string;
		/** The payoff account now, when the person sees one. */
		current?: PayoffAccount;
		inline?: boolean;
		error?: string;
	} = $props();

	let accounts = $state.raw<Account[] | null>(null);
	let failure = $state<unknown>(null);

	$effect(() => {
		untrack(() => void load());
	});

	async function load() {
		failure = null;
		try {
			accounts = await call(api.GET('/accounts'));
		} catch (e) {
			failure = e;
		}
	}

	const choices = $derived.by(() => {
		const list = payoffChoices(accounts ?? []).map((a) => ({ id: a.id, name: a.shownName }));
		if (current && !list.some((a) => a.id === current.accountId))
			list.push({ id: current.accountId, name: current.name });
		return list;
	});
	const none = $derived.by(() => {
		if (!accounts) return failure ? 'Not loaded' : 'Loading';
		return choices.length > 0 ? 'Choose an account' : 'No savings account yet';
	});
</script>

<Field label="Payoff account" {inline} help={payoffAccountHelp} {error}>
	{#snippet input({ id, describedby, invalid })}
		<select
			{id}
			bind:value
			disabled={choices.length === 0}
			aria-describedby={describedby}
			aria-invalid={invalid}
		>
			{#if value === ''}<option value="">{none}</option>{/if}
			{#each choices as a (a.id)}
				<option value={String(a.id)}>{a.name}</option>
			{/each}
		</select>
	{/snippet}
</Field>
{#if failure}
	<LoadFailed text="The savings accounts could not be loaded." error={failure} onretry={load} />
{/if}
