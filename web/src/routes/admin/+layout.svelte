<script lang="ts">
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import { onMount, type Snippet } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import Button from '#lib/components/Button.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { loadMe, signOut } from '#lib/session.ts';

	let { children }: { children: Snippet } = $props();

	// The admin pages have no person shell: no finance tabs, no groups. The
	// layout reads /me first and calls no admin endpoint unless the session
	// is an administrator's.
	let view = $state<'loading' | 'admin' | 'person' | 'failed'>('loading');
	// The error of the last failed load, or null.
	let failure = $state<unknown>(null);
	let signingOut = $state(false);
	let signOutError = $state('');

	async function start() {
		view = 'loading';
		try {
			const me = await loadMe();
			view = me.kind === 'admin' ? 'admin' : 'person';
		} catch (err) {
			// A 401 has already sent the browser to sign in, unless it did so in
			// the last 30 seconds. Then the page offers Sign in again.
			failure = err;
			view = 'failed';
		}
	}

	onMount(start);

	async function leave() {
		signingOut = true;
		signOutError = '';
		try {
			await signOut();
		} catch {
			signOutError = 'Sign-out failed. Try again.';
			signingOut = false;
		}
	}

	const links = [
		{ href: '/admin', route: '/admin', label: 'People' },
		{ href: '/admin/health', route: '/admin/health', label: 'Health' },
		{ href: '/admin/log', route: '/admin/log', label: 'Log' }
	] as const;
</script>

<svelte:head><title>Admin - myFi</title></svelte:head>

{#if view === 'loading'}
	<main class="narrow" role="status" aria-label="Loading">
		<Skeleton class="line" />
		<Skeleton class="block" />
	</main>
{:else if view === 'person'}
	<main class="narrow">
		<h1>Page not found</h1>
		<p>This page does not exist.</p>
		<p><ButtonLink variant="secondary" href={resolve('/(app)/splits')}>Go to Splits</ButtonLink></p>
	</main>
{:else if view === 'failed'}
	<main class="narrow">
		<h1>Admin</h1>
		<LoadFailed text="The page could not be loaded." error={failure} onretry={start} />
	</main>
{:else}
	<header>
		<p class="brand">myFi Admin</p>
		<nav aria-label="Administration">
			<ul>
				{#each links as l (l.href)}
					<li>
						<a
							href={resolve(l.route)}
							aria-current={page.url.pathname.replace(/\/$/, '') === l.href ? 'page' : undefined}
						>
							{l.label}
						</a>
					</li>
				{/each}
			</ul>
		</nav>
		<Button variant="secondary" needsConnection disabled={signingOut} onclick={leave}>
			{signingOut ? 'Signing out' : 'Sign out'}
		</Button>
	</header>
	{#if signOutError}
		<p class="error pad" role="alert">{signOutError}</p>
	{/if}
	<p class="notice">
		This is an administrator login. To use your own finances, sign in with your family account.
	</p>
	<main>{@render children()}</main>
{/if}

<style>
	header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-3);
		padding: var(--space-3);
		border-bottom: 1px solid var(--border);
		background: var(--surface);
	}
	.brand {
		margin: 0;
		font-weight: 650;
	}
	nav {
		flex: 1;
	}
	ul {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	nav a {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		padding: 0 var(--space-3);
		border-radius: var(--radius);
		color: var(--text);
		text-decoration: none;
	}
	nav a[aria-current='page'] {
		background: var(--accent);
		color: var(--on-accent);
		font-weight: 600;
	}
	.notice {
		margin: 0;
		padding: var(--space-2) var(--space-3);
		background: var(--surface2);
		font-size: var(--text-sm);
	}
	main {
		min-height: 100vh;
		padding: var(--space-4) var(--space-3);
		background: var(--bg);
	}
	@media (min-width: 768px) {
		main {
			padding: var(--space-4);
		}
	}
	.narrow {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: var(--space-3);
		max-width: 480px;
		padding: var(--space-5) var(--space-3);
	}
	.narrow p {
		margin: 0;
	}
	.narrow :global(.line) {
		width: 160px;
	}
	.narrow :global(.block) {
		width: 100%;
		height: 96px;
	}
	.error {
		color: var(--attention);
	}
	.pad {
		margin: 0;
		padding: var(--space-2) var(--space-3);
	}
</style>
