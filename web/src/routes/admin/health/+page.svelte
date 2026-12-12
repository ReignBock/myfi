<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError, call, loginURL } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';

	type Health = components['schemas']['AdminHealth'];

	let health = $state<Health | null>(null);
	let error = $state('');

	async function load() {
		error = '';
		health = null;
		try {
			health = await call<Health>(api.GET('/admin/health'));
		} catch (err) {
			if (err instanceof ApiError && err.status === 401) return location.assign(loginURL());
			error = err instanceof Error ? err.message : 'The health check failed.';
		}
	}

	onMount(load);
</script>

<h2>Health</h2>
{#if error}
	<p class="error" role="alert">The health check failed: {error}</p>
	<Button onclick={load}>Try again</Button>
{:else if !health}
	<Card>
		<div class="stack" aria-busy="true"><Skeleton /><Skeleton /><Skeleton /></div>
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
	.error {
		color: var(--attention);
	}
</style>
