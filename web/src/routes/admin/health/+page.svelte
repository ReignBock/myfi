<script lang="ts">
	import { onMount } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';

	type Health = components['schemas']['AdminHealth'];

	let health = $state<Health | null>(null);
	// The error of the last failed load, or null.
	let failure = $state<unknown>(null);

	async function load() {
		failure = null;
		health = null;
		try {
			health = await call<Health>(api.GET('/admin/health'));
		} catch (err) {
			failure = err;
		}
	}

	onMount(load);
</script>

<Page title="Health">
	{#if failure != null}
		<LoadFailed text="The health check could not be loaded." error={failure} onretry={load} />
	{:else if !health}
		<div class="stack" role="status" aria-label="Loading"><Skeleton /><Skeleton /><Skeleton /></div>
	{:else}
		<table class="data">
			<tbody>
				<tr>
					<th scope="row">Version</th>
					<td>{health.version}</td>
				</tr>
				<tr>
					<th scope="row">Database</th>
					<td>{health.databaseOk ? 'Database is answering' : 'Database is not answering'}</td>
				</tr>
				{#if health.databaseOk}
					<tr>
						<th scope="row">Schema version</th>
						<td>{health.schemaVersion}</td>
					</tr>
				{/if}
			</tbody>
		</table>
	{/if}
</Page>

<style>
	table.data {
		max-width: 560px;
	}
	th[scope='row'] {
		width: 40%;
		color: var(--muted);
		font-size: var(--text-sm);
		font-weight: 400;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
</style>
