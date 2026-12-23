<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import AIAccess from '#lib/components/AIAccess.svelte';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import ConnectBank from '#lib/components/ConnectBank.svelte';
	import DateSettings from '#lib/components/DateSettings.svelte';
	import FinanceDays from '#lib/components/FinanceDays.svelte';
	import ProfileHistory from '#lib/components/ProfileHistory.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Section from '#lib/components/Section.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { loadMe, signOut, type Me } from '#lib/session.ts';
	import { setThemeChoice, themeChoice, themeName, type ThemeChoice } from '#lib/theme.ts';

	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	let me = $state<Me | null>(null);
	let failed = $state(false);
	let signingOut = $state(false);
	let signOutFailed = $state(false);
	// A change made on this page loads the Changes list again.
	let historyVersion = $state(0);

	$effect(() => {
		loadMe().then(
			(m) => (me = m),
			() => (failed = true)
		);
	});

	const choices: { value: ThemeChoice; label: string }[] = [
		{ value: 'system', label: themeName('system') },
		{ value: 'dark', label: themeName('dark') },
		{ value: 'light', label: themeName('light') }
	];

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
	<Page title="Profile">
		<div class="ended">
			<p>Your profile could not be loaded. Your sign-in may have ended.</p>
			<div><ButtonLink href="/auth/login">Sign in again</ButtonLink></div>
		</div>
	</Page>
{:else if !me}
	<div class="loading" role="status" aria-label="Loading">
		<Skeleton class="avatar-line" />
		<Skeleton class="line" />
		<Skeleton class="line" />
	</div>
{:else}
	<Page title={me.person?.name ?? 'Profile'} {actions}>
		<div class="sections">
			<div class="part">
				<Section title="Groups" id="groups-title">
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
										<a href={resolve('/(app)/groups/[id]/settings', { id: String(g.id) })}>
											{g.name}
										</a>
									</li>
								{/each}
							</ul>
						{/if}
						<div class="new-group">
							<ButtonLink variant="secondary" href={resolve('/(app)/groups/new')}>
								New group
							</ButtonLink>
							{#if data.groups.length > 0}
								<ButtonLink variant="secondary" href={resolve('/(app)/history')}>
									Group history
								</ButtonLink>
							{/if}
						</div>
					{/if}
				</Section>
			</div>

			<div class="part"><FinanceDays onsaved={() => historyVersion++} /></div>

			<div class="part"><ConnectBank /></div>

			<div class="part">
				<fieldset>
					<legend>Theme</legend>
					{#each choices as c (c.value)}
						<label>
							<input
								type="radio"
								name="theme"
								value={c.value}
								checked={$themeChoice === c.value}
								onchange={() => setThemeChoice(c.value)}
							/>
							{c.label}
						</label>
					{/each}
				</fieldset>
			</div>

			<div class="part"><DateSettings /></div>

			<div class="part"><AIAccess onsaved={() => historyVersion++} /></div>

			<div class="part"><ProfileHistory version={historyVersion} /></div>
		</div>
	</Page>
{/if}

{#snippet actions()}
	<ButtonLink variant="secondary" href={resolve('/(app)/help')}>Help</ButtonLink>
	<div class="leave">
		<Button variant="secondary" needsConnection onclick={leave} disabled={signingOut}>
			{signingOut ? 'Signing out' : 'Sign out'}
		</Button>
		{#if signOutFailed}
			<p class="error" role="alert">Sign-out failed. Try again.</p>
		{/if}
	</div>
{/snippet}

<style>
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
		font-size: var(--text-sm);
	}
	.ended {
		display: grid;
		gap: var(--space-3);
	}
	.leave {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
	}
	/* Each part is a section: its heading, its content, and a divider
	   before the next. Short and independent, they sit in two columns at
	   1600px and up. */
	.sections {
		display: grid;
		column-gap: var(--space-5);
	}
	.part {
		padding: var(--space-4) 0;
		border-top: 1px solid var(--border);
	}
	.part:first-child {
		padding-top: 0;
		border-top: none;
	}
	.sections .part > :global(.section) {
		padding: 0;
	}
	.part :global(h2),
	legend {
		margin: 0 0 var(--space-3);
		padding: 0;
		font-size: var(--text-md);
		font-weight: 600;
	}
	@media (min-width: 1600px) {
		.sections {
			grid-template-columns: 1fr 1fr;
		}
		.part:nth-child(2) {
			padding-top: 0;
			border-top: none;
		}
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li a {
		display: block;
		padding: var(--space-2) 0;
	}
	.new-group {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin: var(--space-2) 0;
	}
	fieldset {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		margin: 0;
		padding: 0;
		border: 0;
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
