<script lang="ts">
	import '../app.css';
	import type { Snippet } from 'svelte';
	import { watchTheme } from '#lib/theme.ts';

	let { children }: { children: Snippet } = $props();

	// static/theme-init.js already set the theme before the first paint. This
	// keeps it in step with the device and with other tabs while the page is open.
	$effect(() => watchTheme());

	// A page restored from the back-forward cache shows what it held when the
	// person left it, even after a sign-out. Reload it, so every screen asks
	// the server again and shows only what the current session may see.
	function restored(event: PageTransitionEvent) {
		if (event.persisted) location.reload();
	}
</script>

<svelte:window onpageshow={restored} />

{@render children()}
