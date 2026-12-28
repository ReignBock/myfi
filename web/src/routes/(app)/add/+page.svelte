<script lang="ts">
	import { untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import type { BillFormState, BillSummary } from '#lib/bills.ts';
	import BillEditor from '#lib/components/BillEditor.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { onScreen } from '#lib/onScreen.ts';
	import { loadMe, type Me } from '#lib/session.ts';

	// Adds a bill. ?group= names the group whose Splits the person came from: the
	// form then opens with Split on, and Save goes back there.
	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	const groupParam = $derived(page.url.searchParams.get('group'));
	const named = $derived(data.groups.find((g) => String(g.id) === groupParam));

	let loaded = $state.raw<{ me: Me; accounts: components['schemas']['Account'][] } | null>(null);
	let failure = $state<unknown>(null);
	const here = onScreen();

	$effect(() => {
		untrack(() => void load());
	});

	async function load() {
		failure = null;
		try {
			const [me, accounts] = await Promise.all([loadMe(), call(api.GET('/accounts'))]);
			loaded = { me, accounts };
		} catch (e) {
			failure = e ?? new Error('The form could not be loaded');
		}
	}

	async function saved(bill: BillSummary | undefined, form: BillFormState) {
		if (!bill) return;
		const id = String(bill.id);
		if (named && form.splitOn && form.split?.groupId === named.id) {
			// A date in a settled month counts in the next one that is not.
			const month = await call(
				api.GET('/bills/{billId}', { params: { path: { billId: bill.id } } })
			)
				.then((b) => b.dues.find((d) => d.entry)?.entry?.month)
				.catch(() => undefined);
			const query = month ? `&month=${month}` : '';
			if (!here()) return;
			await goto(resolve(`/(app)/splits?group=${named.id}${query}`));
			return;
		}
		if (here()) await goto(resolve('/(app)/bills/[id]', { id }));
	}
</script>

<Page title="Add bill">
	{#if failure != null || data.groupsError}
		<LoadFailed
			text="This form could not be loaded."
			error={failure ?? data.groupsError}
			onretry={() => {
				void load();
				if (data.groupsError) void refreshAll();
			}}
		/>
	{:else if !loaded}
		<div class="form stack" role="status" aria-label="Loading">
			{#each [1, 2, 3, 4, 5] as n (n)}<Skeleton class="sk-field" />{/each}
			<Skeleton class="sk-button" />
		</div>
	{:else}
		<div class="form">
			<BillEditor
				me={loaded.me}
				accounts={loaded.accounts}
				groups={data.groups}
				startSplit={!!named}
				firstGroup={named?.id}
				onsaved={saved}
			/>
		</div>
	{/if}
</Page>

<style>
	.stack {
		display: grid;
		gap: var(--space-3);
	}
	.stack :global(.sk-field) {
		height: 64px;
	}
	.stack :global(.sk-button) {
		height: 44px;
	}
	@media (min-width: 768px) {
		.form {
			max-width: 480px;
		}
	}
</style>
