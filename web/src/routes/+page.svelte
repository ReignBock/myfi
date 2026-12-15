<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api } from '#lib/api/client.ts';
	import { landingPath, shownCount } from '#lib/overview.ts';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';

	let state = $state<'loading' | 'signedOut' | 'unreachable'>('loading');
	let live = true;

	// /me is read directly, not through call(), so a 401 shows the signed-out
	// page here instead of redirecting. Only a 401 means signed out: a server
	// error or a failed request means myFi cannot be reached right now.

	// Sign-in lands here. A person who can see an account opens Overview,
	// anyone else Splits. When the accounts cannot be read, Splits it is.
	// Neither page sends anyone back here, so this cannot loop.
	async function check() {
		state = 'loading';
		try {
			const { data, response } = await api.GET('/me');
			if (!live) return;
			if (response.ok && data) {
				let count = 0;
				if (data.kind !== 'admin') {
					const accounts = await api.GET('/accounts').catch(() => null);
					if (!live) return;
					count = shownCount(accounts?.data ?? []);
				}
				const to = landingPath(data.kind, count);
				const href = {
					'/admin': resolve('/admin'),
					'/overview': resolve('/(app)/overview'),
					'/splits': resolve('/(app)/splits')
				}[to];
				await goto(href, { replaceState: true });
				return;
			}
			if (response.status === 401) {
				state = 'signedOut';
				return;
			}
		} catch {
			// The request failed: the server cannot be reached.
		}
		if (live) state = 'unreachable';
	}

	$effect(() => {
		live = true;
		void check();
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
	{:else if state === 'unreachable'}
		<p role="alert">myFi is not reachable right now.</p>
		<Button onclick={check}>Try again</Button>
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
