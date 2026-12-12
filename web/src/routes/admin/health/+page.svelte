<script lang="ts">
	import { onMount } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Card from '#lib/components/Card.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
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

<h2>Health</h2>
{#if failure != null}
	<LoadFailed text="The health check could not be loaded." error={failure} onretry={load} />
{:else if !health}
	<Card>
		<div class="stack" role="status" aria-label="Loading"><Skeleton /><Skeleton /><Skeleton /></div>
	</Card>
{:else}
	<Card>
		<dl>
			<dt>Version</dt>
			<dd>{health.version}</dd>
			<dt>Database</dt>
			<dd>{health.databaseOk ? 'Database is answering' : 'Database is not answering'}</dd>
			{#if health.databaseOk}
				<dt>Schema version</dt>
				<dd>{health.schemaVersion}</dd>
			{/if}
		</dl>
	</Card>
{/if}

<style>
	h2 {
		margin: 0 0 var(--space-3);
		font-size: var(--text-lg);
	}
	dl {
		display: grid;
		grid-template-columns: max-content 1fr;
		gap: var(--space-2) var(--space-3);
		margin: 0;
	}
	dt {
		color: var(--muted);
	}
	dd {
		margin: 0;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
</style>
