<script lang="ts">
	import Page from '#lib/components/Page.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
</script>

<main>
	<Page title="myFi" narrow>
		<div class="stack">
			<p>You don't have access to myFi. Ask the person who runs it to add you.</p>
			<!-- The server does not pass a prompt option to the provider, so this starts a plain sign-in. -->
			<ButtonLink href="/auth/login">Sign in with another account</ButtonLink>
		</div>
	</Page>
</main>

<style>
	main {
		min-height: 100vh;
		padding: var(--space-5) var(--space-3);
		background: var(--bg);
	}
	.stack {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
</style>
