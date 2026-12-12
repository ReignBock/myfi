<script lang="ts">
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';
	import AppShell from '#lib/components/AppShell.svelte';

	let {
		data,
		children
	}: { data: { groups: { id: number; name: string }[]; groupsError: boolean }; children: Snippet } =
		$props();
</script>

<AppShell path={page.url.pathname} groups={data.groups} groupsError={data.groupsError}>
	{@render children()}
</AppShell>
