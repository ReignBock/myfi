<script lang="ts">
	import type { Snippet } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		msUntil,
		syncLimitText,
		syncNowReady,
		syncResultText,
		syncStatus
	} from '#lib/bankConnection.ts';
	import { syncNowHelp } from '#lib/help.ts';
	import Button from './Button.svelte';
	import HelpTip from './HelpTip.svelte';
	import SyncStatus from './SyncStatus.svelte';
	import { formatDate, formatDateTime, formatTime } from '#lib/dates.svelte.ts';

	type Connection = components['schemas']['Connection'];

	// Sync now for an open connection: the button, the time it can run again,
	// and what the sync did. It is disabled offline, while a sync runs, and
	// until the connection's next allowed time, and a timer turns it back on.
	// onsynced runs after every attempt, so the page can reload what changed.
	// actions are more buttons beside it; syncing is bindable so they can
	// wait for the sync too. With limit off (a page header) it is compact: a
	// status dot with how long ago it synced (the exact time on hover), the
	// runs left as a count on the button, and "Next at" on the button while it
	// waits.

	let {
		conn,
		onsynced,
		actions,
		limit = true,
		syncing = $bindable(false)
	}: {
		conn: Connection;
		onsynced: () => Promise<void> | void;
		actions?: Snippet;
		/** The full layout, with the runs left as a sentence; off for the compact header one. */
		limit?: boolean;
		syncing?: boolean;
	} = $props();

	let message = $state('');
	let error = $state('');
	let now = $state(new Date());
	// The next allowed time a sync answered with, until the page's own
	// connection holds it.
	let answered = $state<{ id: number; at: string } | null>(null);

	const next = $derived.by(() => {
		const own = conn.nextSyncNowAt;
		const got = answered?.id === conn.id ? answered.at : undefined;
		if (!own || !got) return own ?? got;
		return Date.parse(got) > Date.parse(own) ? got : own;
	});
	const ready = $derived(syncNowReady(next, now));
	const status = $derived(syncStatus(conn, now));
	const nextText = $derived.by(() => {
		if (!next) return '';
		const sameDay = formatDate(next) === formatDate(now.toISOString());
		return `Next at ${sameDay ? formatTime(next) : formatDateTime(next)}`;
	});

	// Keep "12 min ago" current in the compact layout.
	$effect(() => {
		if (limit) return;
		const timer = setInterval(() => (now = new Date()), 60_000);
		return () => clearInterval(timer);
	});

	// Enable Sync now again when its time comes.
	$effect(() => {
		const wait = msUntil(next, now);
		if (wait === 0) return;
		const timer = setTimeout(() => (now = new Date()), wait + 1000);
		return () => clearTimeout(timer);
	});

	// The page can start a sync itself too: Connect runs one right away.
	export async function sync() {
		const id = conn.id;
		syncing = true;
		message = '';
		error = '';
		try {
			const r = await call(
				api.POST('/connections/{connectionId}/sync', { params: { path: { connectionId: id } } })
			);
			message = syncResultText(r);
			answered = { id, at: r.nextAllowed };
		} catch (err) {
			error = problemText(err, 'The sync did not run. Try again.');
		} finally {
			syncing = false;
			now = new Date();
		}
		// The page reloads the new last synced time, or after a refusal the
		// time Sync now can run again.
		await onsynced();
		now = new Date();
	}
</script>

<div class={['sync', { end: !limit }]}>
	{#if limit && syncLimitText(conn.syncNowLeft)}
		<p class="muted">{syncLimitText(conn.syncNowLeft)}</p>
	{/if}
	<div class="actions">
		{#if !limit}
			<p class="sync-status"><SyncStatus {...status} at={conn.lastSyncedAt} /></p>
		{/if}
		<HelpTip label="Sync now" parts={syncNowHelp(conn.syncNowLeft)}>
			{#snippet control(tip)}
				<Button needsConnection disabled={!ready || syncing} onclick={sync} describedby={tip}>
					{#if syncing}
						Syncing
					{:else if !limit && !ready && next}
						{nextText}
					{:else}
						Sync now{#if !limit && conn.syncNowLeft !== undefined}<span
								class="count"
								aria-hidden="true"
							>
								{conn.syncNowLeft}
							</span><span class="visually-hidden">
								, {conn.syncNowLeft} of 10 left in 24 hours
							</span>{/if}
					{/if}
				</Button>
			{/snippet}
		</HelpTip>
		{@render actions?.()}
	</div>
	{#if syncing}
		<p class="progress" role="status">
			<span class="spinner" aria-hidden="true"></span>
			Syncing. This can take a minute.
		</p>
	{/if}
	{#if limit && !ready && next && !syncing}
		<p class="muted">Available again at {formatDateTime(next)}.</p>
	{/if}
	{#if message}
		<p role="status">{message}</p>
	{/if}
	{#if error}
		<p class="error" role="alert">{error}</p>
	{/if}
</div>

<style>
	.sync {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	/* In a page header: lined up at the right. */
	.end {
		align-items: flex-end;
		gap: var(--space-2);
		text-align: right;
	}
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.error {
		color: var(--attention);
	}
	.progress {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.spinner {
		flex: none;
		width: var(--space-3);
		height: var(--space-3);
		border: 2px solid var(--border);
		border-top-color: var(--accent);
		border-radius: 50%;
		animation: spin 0.8s linear infinite;
	}
	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.spinner {
			animation: none;
			border-color: var(--accent);
		}
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
	}
	.sync-status {
		margin-right: var(--space-2);
	}
	@media (max-width: 767px) {
		.sync-status {
			flex-basis: 100%;
		}
	}
	.count {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border-radius: 999px;
		background: color-mix(in srgb, currentColor 18%, transparent);
		font-size: var(--text-xs);
		font-variant-numeric: tabular-nums;
	}
</style>
