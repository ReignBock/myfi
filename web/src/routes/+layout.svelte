<script lang="ts">
	import '../app.css';
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';
	import AppShell from '#lib/components/AppShell.svelte';
	import { applyTheme, loadThemeChoice } from '#lib/theme.ts';

	let { children }: { children: Snippet } = $props();

	// static/theme-init.js already set the theme before the first paint. This
	// keeps it in step when the device's setting changes while the page is open.
	$effect(() => {
		const query = window.matchMedia('(prefers-color-scheme: light)');
		const update = () => applyTheme(loadThemeChoice());
		query.addEventListener('change', update);
		return () => query.removeEventListener('change', update);
	});
</script>

<!-- Task 22 loads the person's groups and passes them here. -->
<AppShell path={page.url.pathname} groups={[]}>
	{@render children()}
</AppShell>
