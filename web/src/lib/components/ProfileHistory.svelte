<script lang="ts">
	import { api, call } from '#lib/api/client.ts';
	import { withSource } from '#lib/historyText.ts';
	import PagedHistory from './PagedHistory.svelte';

	// The changes to the signed-in person's profile: finance days and the AI
	// switches. A finance day panel's changes are in the panel's History.

	let { version = 0 }: { version?: number } = $props();

	async function fetchPage(next: string | number | null) {
		const query = next == null ? {} : { before: Number(next) };
		const page = await call(api.GET('/profile/history', { params: { query } }));
		return {
			entries: page.entries.map((e) => withSource(e, 'profile')),
			next: page.nextBefore ?? null
		};
	}
</script>

<section aria-labelledby="profile-changes-title">
	<h2 id="profile-changes-title">Changes</h2>
	<PagedHistory {fetchPage} {version} label="changes" />
</section>

<style>
	h2 {
		margin-bottom: var(--space-2);
	}
</style>
