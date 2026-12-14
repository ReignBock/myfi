<script lang="ts">
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { msUntil, syncNowReady, syncResultText } from '#lib/bankConnection.ts';
	import { formatDayTime } from '#lib/historyText.ts';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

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
	let syncMessage = $state('');
	let syncError = $state('');
	let now = $state(new Date());
	let disconnectDialog = $state<ConfirmDialog>();

	// A person has one connection: the open one, else the latest.
	const conn = $derived(conns?.find((c) => c.status === 'connected') ?? conns?.at(-1));
	const connected = $derived(conn?.status === 'connected');
	const ready = $derived(syncNowReady(conn?.nextSyncNowAt, now));

	$effect(() => {
		void load();
	});

	// Enable Sync now again when its time comes.
	$effect(() => {
		const wait = msUntil(conn?.nextSyncNowAt, now);
		if (wait === 0) return;
		const timer = setTimeout(() => (now = new Date()), wait + 1000);
		return () => clearTimeout(timer);
	});

	// A quiet load keeps what the section shows when it fails.
	async function load(quiet = false) {
		if (!quiet) loadError = null;
		try {
			conns = await call(api.GET('/connections'));
			now = new Date();
		} catch (err) {
			if (!quiet) loadError = err ?? new Error('The bank connection could not be loaded');
		}
	}

	function problemText(err: unknown, fallback: string): string {
		return err instanceof ApiError && err.problem.detail ? err.problem.detail : fallback;
	}

	async function connect(e: SubmitEvent) {
		e.preventDefault();
		const setupToken = token.trim();
		token = '';
		connectError = '';
		syncMessage = '';
		syncError = '';
		if (!setupToken) {
			connectError = 'Paste the setup token from SimpleFIN Bridge.';
			return;
		}
		connecting = true;
		try {
			await call(api.POST('/connections', { body: { setupToken } }));
			await load();
		} catch (err) {
			connectError = problemText(err, 'Could not connect. Try again.');
		} finally {
			connecting = false;
		}
	}

	async function sync() {
		if (!conn) return;
		const id = conn.id;
		syncing = true;
		syncMessage = '';
		syncError = '';
		try {
			const r = await call(
				api.POST('/connections/{connectionId}/sync', { params: { path: { connectionId: id } } })
			);
			syncMessage = syncResultText(r);
			conns = (conns ?? []).map((c) => (c.id === id ? { ...c, nextSyncNowAt: r.nextAllowed } : c));
			now = new Date();
		} catch (err) {
			syncError = problemText(err, 'The sync did not run. Try again.');
		} finally {
			syncing = false;
		}
		// The list holds the new last synced time, or after a refusal the
		// time Sync now can run again.
		await load(true);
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
		syncMessage = '';
		syncError = '';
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
			<div class="actions">
				<Button needsConnection disabled={!ready || syncing} onclick={sync}>
					{syncing ? 'Syncing' : 'Sync now'}
				</Button>
				<Button
					variant="secondary"
					needsConnection
					disabled={syncing}
					onclick={(e) => disconnectDialog?.show(e.currentTarget as HTMLElement)}
				>
					Disconnect
				</Button>
			</div>
			{#if !ready && conn.nextSyncNowAt}
				<p class="muted">
					You can use Sync now again from {formatDayTime(conn.nextSyncNowAt, timeZone)}.
				</p>
			{/if}
			{#if syncMessage}
				<p role="status">{syncMessage}</p>
			{/if}
			{#if syncError}
				<p class="error" role="alert">{syncError}</p>
			{/if}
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
	.error {
		color: var(--attention);
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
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
