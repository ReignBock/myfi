<script lang="ts">
	import '../app.css';
	import type { Snippet } from 'svelte';
	import { watchTheme } from '#lib/theme.ts';

	let { children }: { children: Snippet } = $props();

	// static/theme-init.js already set the theme before the first paint. This
	// keeps it in step with the device and with other tabs while the page is open.
	$effect(() => watchTheme());
</script>

{@render children()}
