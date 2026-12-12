<script lang="ts">
	import ButtonLink from '#lib/components/ButtonLink.svelte';
</script>

<main>
	<h1>myFi</h1>
	<p>You don't have access to myFi. Ask the person who runs it to add you.</p>
	<!-- The server does not pass a prompt option to the provider, so this starts a plain sign-in. -->
	<ButtonLink href="/auth/login">Sign in with another account</ButtonLink>
</main>

<style>
	main {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: var(--space-3);
		max-width: 480px;
		margin: 0 auto;
		padding: var(--space-5) var(--space-3);
	}
	h1 {
		font-size: var(--text-xl);
	}
	p {
		margin: 0;
	}
</style>
