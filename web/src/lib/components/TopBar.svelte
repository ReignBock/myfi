<script lang="ts">
	import { resolve } from '$app/paths';
	import Popup from './Popup.svelte';

	// The phone top bar: the app's name, and the person's initial, which
	// opens Profile, Income, History and Help. The sidebar holds those on desktop.
	let { name }: { name: string | null } = $props();

	let menu = $state<Popup>();
	let button = $state<HTMLButtonElement>();
	let open = $state(false);
	const initial = $derived((name ?? '').trim().charAt(0).toUpperCase() || '?');
</script>

<header class="topbar">
	<span class="brand">myFi</span>
	<button
		type="button"
		class="me"
		aria-label="Your menu"
		aria-haspopup="dialog"
		aria-expanded={open}
		bind:this={button}
		onclick={() => {
			open = true;
			if (button) menu?.open(button);
		}}
	>
		{initial}
	</button>
</header>

<Popup
	bind:this={menu}
	label="Your menu"
	heading={name ?? undefined}
	onclose={() => (open = false)}
>
	<ul class="menu-list">
		<li><a href={resolve('/(app)/profile')} onclick={() => menu?.close()}>Profile</a></li>
		<li><a href={resolve('/(app)/income')} onclick={() => menu?.close()}>Income</a></li>
		<li><a href={resolve('/(app)/history')} onclick={() => menu?.close()}>History</a></li>
		<li><a href={resolve('/(app)/help')} onclick={() => menu?.close()}>Help</a></li>
	</ul>
</Popup>

<style>
	.topbar {
		display: flex;
		align-items: center;
		justify-content: space-between;
		height: 52px;
		padding: 0 var(--space-3);
		border-bottom: 1px solid var(--border);
		background: var(--sidebar);
	}
	.brand {
		font-weight: 700;
	}
	.me {
		width: 36px;
		height: 36px;
		padding: 0;
		border: 1px solid var(--border);
		border-radius: 50%;
		background: var(--surface2);
		color: var(--text);
		font: inherit;
		font-weight: 700;
		cursor: pointer;
	}
	@media (min-width: 768px) {
		.topbar {
			display: none;
		}
	}
</style>
