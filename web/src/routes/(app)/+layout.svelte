<script lang="ts">
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';
	import AppShell from '#lib/components/AppShell.svelte';

	let {
		data,
		children
	}: {
		data: { groups: { id: number; name: string }[]; groupsError: unknown; name: string | null };
		children: Snippet;
	} = $props();

	// The Splits page names its group in the address; the sidebar marks that group.
	const groupId = $derived.by(() => {
		if (page.url.pathname !== '/splits') return null;
		const id = Number(page.url.searchParams.get('group'));
		return Number.isInteger(id) && id > 0 ? id : null;
	});
</script>

<AppShell
	path={page.url.pathname}
	groups={data.groups}
	groupsError={data.groupsError != null}
	{groupId}
	name={data.name}
>
	{@render children()}
</AppShell>
