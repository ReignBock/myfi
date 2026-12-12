<script lang="ts">
	import { isSignedOut, loginURL } from '#lib/api/client.ts';
	import Button from './Button.svelte';
	import ButtonLink from './ButtonLink.svelte';

	// What a screen shows when a load fails: what failed, then Try again. When
	// the session has ended (a 401), Try again cannot help, so it offers
	// Sign in again, which comes back to this page.
	let { text, error, onretry }: { text: string; error: unknown; onretry: () => void } = $props();

	const signedOut = $derived(isSignedOut(error));
</script>

<div class="failed">
	<p>{text}</p>
	{#if signedOut}
		<p>Your sign-in has ended.</p>
		<div><ButtonLink href={loginURL()}>Sign in again</ButtonLink></div>
	{:else}
		<div><Button variant="secondary" onclick={onretry}>Try again</Button></div>
	{/if}
</div>

<style>
	.failed {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
</style>
