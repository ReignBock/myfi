<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import AIAccess from '#lib/components/AIAccess.svelte';
	import Avatar from '#lib/components/Avatar.svelte';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Card from '#lib/components/Card.svelte';
	import ConnectBank from '#lib/components/ConnectBank.svelte';
	import DateSettings from '#lib/components/DateSettings.svelte';
	import FinanceDays from '#lib/components/FinanceDays.svelte';
	import ProfileHistory from '#lib/components/ProfileHistory.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { loadMe, signOut, type Me } from '#lib/session.ts';
	import { applyTheme, loadThemeChoice, saveThemeChoice, type ThemeChoice } from '#lib/theme.ts';

	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	let me = $state<Me | null>(null);
	let failed = $state(false);
	let signingOut = $state(false);
	let signOutFailed = $state(false);
	// A change made on this page loads the Changes list again.
	let historyVersion = $state(0);
	let choice = $state<ThemeChoice>(loadThemeChoice());

	$effect(() => {
		loadMe().then(
			(m) => (me = m),
			() => (failed = true)
		);
	});

	const choices: { value: ThemeChoice; label: string }[] = [
		{ value: 'system', label: 'System' },
		{ value: 'dark', label: 'Dark' },
		{ value: 'light', label: 'Light' }
	];

	function pick(value: ThemeChoice) {
		choice = value;
		saveThemeChoice(value);
		applyTheme(value);
	}

	async function leave() {
		signingOut = true;
		signOutFailed = false;
		try {
			await signOut();
		} catch {
			signingOut = false;
			signOutFailed = true;
		}
	}
</script>

{#if failed}
	<h1>Profile</h1>
	<p>Your profile could not be loaded. Your sign-in may have ended.</p>
	<ButtonLink href="/auth/login">Sign in again</ButtonLink>
{:else if !me}
	<div class="loading" role="status" aria-label="Loading">
		<Skeleton class="avatar-line" />
		<Skeleton class="line" />
		<Skeleton class="line" />
	</div>
{:else}
	<div class="stack">
		<div class="who">
			<Avatar name={me.person?.name ?? ''} picture={me.person?.pictureUrl} />
			<h1>{me.person?.name}</h1>
		</div>

		<Card>
			<h2>Groups</h2>
			{#if data.groupsError}
				<LoadFailed
					text="Groups could not be loaded."
					error={data.groupsError}
					onretry={() => refreshAll()}
				/>
			{:else}
				{#if data.groups.length === 0}
					<p class="muted">You are not in a group yet.</p>
				{:else}
					<ul>
						{#each data.groups as g (g.id)}
							<li>
								<a href={resolve('/(app)/groups/[id]/settings', { id: String(g.id) })}>{g.name}</a>
							</li>
						{/each}
					</ul>
				{/if}
				<a class="new" href={resolve('/(app)/groups/new')}>New group</a>
				{#if data.groups.length > 0}
					<a class="new" href={resolve('/(app)/history')}>Group history</a>
				{/if}
			{/if}
		</Card>

		<Card>
			<FinanceDays onsaved={() => historyVersion++} />
			<p class="panels">
				<a href={resolve('/(app)/finance-day')}>Open the finance day</a> to set each budget panel's spending
				amount, pay, and default paying account.
			</p>
		</Card>

		<Card>
			<ConnectBank />
		</Card>

		<Card>
			<fieldset>
				<legend>Theme</legend>
				{#each choices as c (c.value)}
					<label>
						<input
							type="radio"
							name="theme"
							value={c.value}
							checked={choice === c.value}
							onchange={() => pick(c.value)}
						/>
						{c.label}
					</label>
				{/each}
			</fieldset>
		</Card>

		<Card>
			<DateSettings />
		</Card>

		<Card>
			<AIAccess onsaved={() => historyVersion++} />
		</Card>

		<Card>
			<ProfileHistory version={historyVersion} />
		</Card>

		<p><a href={resolve('/(app)/help')}>Help</a></p>

		<div>
			<Button variant="secondary" needsConnection onclick={leave} disabled={signingOut}>
				{signingOut ? 'Signing out' : 'Sign out'}
			</Button>
			{#if signOutFailed}
				<p class="error" role="alert">Sign-out failed. Try again.</p>
			{/if}
		</div>
	</div>
{/if}

<style>
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		align-items: flex-start;
	}
	.stack > :global(*) {
		align-self: stretch;
	}
	.stack > div:last-child {
		align-self: flex-start;
	}
	.who {
		display: flex;
		align-items: center;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.panels {
		margin-top: var(--space-3);
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
	}
	h2 {
		margin-bottom: var(--space-2);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li a,
	.new {
		display: block;
		padding: var(--space-2) 0;
	}
	.new {
		font-weight: 600;
	}
	fieldset {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		margin: 0;
		padding: 0;
		border: 0;
	}
	legend {
		margin-bottom: var(--space-2);
		padding: 0;
		font-size: var(--text-md);
		font-weight: 600;
	}
	label {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 44px;
	}
	.loading {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.loading :global(.avatar-line) {
		height: var(--space-5);
		width: 50%;
	}
	.loading :global(.line) {
		height: var(--space-5);
	}
</style>
