<script lang="ts">
	import { tick } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { formatDayTime } from '#lib/historyText.ts';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';
	import SyncNowControl from './SyncNowControl.svelte';

	type Connection = components['schemas']['Connection'];

	// The person's SimpleFIN Bridge connection: connect with a setup token,
	// Sync now, and disconnect. The setup token lives only in the field until
	// Connect is pressed. Then the field is cleared before the request goes
	// out, and nothing keeps it.

	let { timeZone }: { timeZone: string } = $props();

	const uid = $props.id();

	let conns = $state<Connection[] | null>(null);
	let loadError = $state<unknown>(null);
	let token = $state('');
	let connecting = $state(false);
	let connectError = $state('');
	let syncing = $state(false);
	let disconnectDialog = $state<ConfirmDialog>();
	let syncControl = $state<SyncNowControl>();

	// A person has one connection: the open one, else the latest.
	const conn = $derived(conns?.find((c) => c.status === 'connected') ?? conns?.at(-1));
	const connected = $derived(conn?.status === 'connected');

	$effect(() => {
		void load();
	});

	// A quiet load keeps what the section shows when it fails.
	async function load(quiet = false) {
		if (!quiet) loadError = null;
		try {
			conns = await call(api.GET('/connections'));
		} catch (err) {
			if (!quiet) loadError = err ?? new Error('The bank connection could not be loaded');
		}
	}

	async function connect(e: SubmitEvent) {
		e.preventDefault();
		const setupToken = token.trim();
		token = '';
		connectError = '';
		if (!setupToken) {
			connectError = 'Paste the setup token from SimpleFIN Bridge.';
			return;
		}
		connecting = true;
		try {
			await call(api.POST('/connections', { body: { setupToken } }));
			await load();
			connecting = false;
			// The first sync runs right away. Its result and the time Sync now can
			// run again show as after a press of Sync now.
			await tick();
			await syncControl?.sync();
		} catch (err) {
			connectError = problemText(err, 'Could not connect. Try again.');
		} finally {
			connecting = false;
		}
	}

	async function disconnect(): Promise<string | void> {
		if (!conn) return;
		try {
			await call(
				api.DELETE('/connections/{connectionId}', {
					params: { path: { connectionId: conn.id } }
				})
			);
		} catch (err) {
			return problemText(err, 'Could not disconnect. Try again.');
		}
		await load(true);
	}
</script>

<section aria-labelledby="{uid}-title">
	<h2 id="{uid}-title">Bank connection</h2>
	{#if loadError}
		<LoadFailed
			text="The bank connection could not be loaded."
			error={loadError}
			onretry={() => load()}
		/>
	{:else if !conns}
		<div class="loading" role="status" aria-label="Loading">
			<Skeleton class="line" />
			<Skeleton class="line" />
		</div>
	{:else}
		{#if conn && connected}
			<p><strong>Connected</strong> to SimpleFIN Bridge. It syncs once a day.</p>
			<p class="muted">
				{conn.lastSyncedAt
					? `Last synced ${formatDayTime(conn.lastSyncedAt, timeZone)}.`
					: 'Not synced yet.'}
			</p>
			{#if conn.lastSyncedAt && !conn.historyComplete}
				<p class="muted">Older history is still being read. This can take a few days.</p>
			{/if}
			<SyncNowControl
				bind:this={syncControl}
				{conn}
				{timeZone}
				onsynced={() => load(true)}
				bind:syncing
			>
				{#snippet actions()}
					<Button
						variant="secondary"
						needsConnection
						disabled={syncing}
						onclick={(e) => disconnectDialog?.show(e.currentTarget as HTMLElement)}
					>
						Disconnect
					</Button>
				{/snippet}
			</SyncNowControl>
		{:else}
			{#if conn}
				<p>
					<strong>Disconnected</strong>. Your accounts stay but no longer sync. Paste a new setup
					token to connect again.
				</p>
			{:else}
				<p class="muted">
					Connect SimpleFIN Bridge to sync your bank accounts. In SimpleFIN Bridge, create a setup
					token and paste it here. myFi uses it once and does not keep it.
				</p>
			{/if}
			<form onsubmit={connect}>
				<Field label="Setup token" error={connectError}>
					{#snippet input({ id, describedby, invalid })}
						<input
							{id}
							type="password"
							autocomplete="off"
							spellcheck="false"
							aria-describedby={describedby}
							aria-invalid={invalid}
							bind:value={token}
						/>
					{/snippet}
				</Field>
				<div>
					<Button type="submit" needsConnection disabled={connecting}>
						{connecting ? 'Connecting' : 'Connect'}
					</Button>
				</div>
			</form>
		{/if}
	{/if}
</section>

<ConfirmDialog
	bind:this={disconnectDialog}
	title="Disconnect SimpleFIN Bridge?"
	confirmLabel="Disconnect"
	busyLabel="Disconnecting"
	onconfirm={disconnect}
>
	{#snippet body()}
		<p>Your synced accounts and their history stay. They stop syncing until you connect again.</p>
	{/snippet}
</ConfirmDialog>

<style>
	section,
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	h2,
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.loading {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.loading :global(.line) {
		height: var(--space-5);
	}
</style>
