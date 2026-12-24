<script lang="ts">
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { withSource } from '#lib/historyText.ts';
	import PagedHistory from './PagedHistory.svelte';

	// One account's changes, for everyone who can see the account. The server
	// sends them all at once, oldest first.

	let {
		account,
		version = 0
	}: {
		account: components['schemas']['HistoryAccount'];
		version?: number;
	} = $props();

	async function fetchPage() {
		const { id, shownName, kind, currency } = account;
		const list = await call(
			api.GET('/accounts/{accountId}/history', { params: { path: { accountId: id } } })
		);
		const entries = list.map((e) => withSource(e, 'account', { id, shownName, kind, currency }));
		return { entries: entries.reverse(), next: null };
	}
</script>

<h2 id="history-title" class="popup-title">Account History</h2>
<PagedHistory {fetchPage} {version} label="history" />
