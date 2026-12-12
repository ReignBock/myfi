<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api } from '#lib/api/client.ts';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';

	let state = $state<'loading' | 'signedOut'>('loading');

	// /me is read directly, not through call(), so a 401 shows the signed-out
	// page here instead of redirecting to sign-in.
	$effect(() => {
		let live = true;
		(async () => {
			try {
				const { data, response } = await api.GET('/me');
				if (!live) return;
				if (response.ok && data) {
					await goto(data.kind === 'admin' ? resolve('/admin') : resolve('/(app)/splits'), {
						replaceState: true
					});
					return;
				}
			} catch {
				// The server could not be reached: offer sign-in.
			}
			if (live) state = 'signedOut';
		})();
		return () => {
			live = false;
		};
	});
</script>

<main>
	<h1>myFi</h1>
	{#if state === 'loading'}
		<div class="loading" role="status" aria-label="Loading">
			<Skeleton class="line" />
		</div>
	{:else}
		<p>Share bills with your family and see who owes whom.</p>
		<ButtonLink href="/auth/login">Sign in</ButtonLink>
	{/if}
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
	.loading {
		width: 100%;
	}
	.loading :global(.line) {
		height: var(--space-4);
	}
</style>
