<script lang="ts">
	import { api, call } from '#lib/api/client.ts';
	import PagedHistory from './PagedHistory.svelte';

	// The signed-in person's own changes, newest first, a page at a time:
	// finance days, the AI switches, and their Mine panel's settings. Only
	// this person's rows come back.

	let { timeZone, version = 0 }: { timeZone: string; version?: number } = $props();

	function fetchPage(before: number | null) {
		return call(
			api.GET('/profile/history', { params: { query: before == null ? {} : { before } } })
		);
	}
</script>

<section aria-labelledby="profile-changes-title">
	<h2 id="profile-changes-title">Changes</h2>
	<PagedHistory {fetchPage} {timeZone} {version} label="changes" />
</section>

<style>
	h2 {
		margin-bottom: var(--space-2);
	}
</style>
