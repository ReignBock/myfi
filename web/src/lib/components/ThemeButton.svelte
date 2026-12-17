<script lang="ts">
	import {
		nextTheme,
		setThemeChoice,
		themeButtonLabel,
		themeChoice,
		themeName
	} from '#lib/theme.ts';

	// The sidebar's theme button. The icon shows the current choice: a sun for
	// Light, a moon for Dark, and for Auto half a sun and half a moon with an
	// A on top of them. Each click moves to the next choice, the same one
	// Profile's Theme radios set on this device.

	const uid = $props.id();
	const label = $derived(themeButtonLabel($themeChoice));
	// Said after a click, for screen readers that do not read a changed
	// label again. Empty until the first click.
	let said = $state('');

	function cycle() {
		const next = nextTheme($themeChoice);
		setThemeChoice(next);
		said = `Theme: ${themeName(next)}.`;
	}
	// The A, drawn on top. A wider copy of it cuts the sun and moon away
	// around the letter, so it reads on any background.
	const letter = 'M9.25 16.5L12 8.5l2.75 8M10.2 13.8h3.6';
</script>

<button type="button" class="theme" aria-label={label} title={label} onclick={cycle}>
	<svg
		viewBox="0 0 24 24"
		width="24"
		height="24"
		fill="none"
		stroke="currentColor"
		stroke-width="2"
		stroke-linecap="round"
		stroke-linejoin="round"
		aria-hidden="true"
	>
		{#if $themeChoice === 'light'}
			<circle cx="12" cy="12" r="4" />
			<path
				d="M12 2v2M12 20v2M2 12h2M20 12h2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"
			/>
		{:else if $themeChoice === 'dark'}
			<path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z" />
		{:else}
			<mask id="{uid}-cut" maskUnits="userSpaceOnUse" x="0" y="0" width="24" height="24">
				<rect width="24" height="24" fill="white" stroke="none" />
				<path d={letter} stroke="black" stroke-width="4.5" />
			</mask>
			<g mask="url(#{uid}-cut)">
				<path d="M12 2v3.5M12 18.5V22" />
				<path d="M12 5a7 7 0 0 0 0 14" />
				<path d="M1.5 12H3M4.2 4.2l1.1 1.1M4.2 19.8l1.1-1.1" />
				<path d="M13.5 2.5a9.5 9.5 0 0 1 0 19a6 9.5 0 0 0 0-19" />
			</g>
			<path d={letter} />
		{/if}
	</svg>
</button>
<span class="visually-hidden" role="status">{said}</span>

<style>
	.theme {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		padding: 0;
		border: 0;
		border-radius: var(--radius);
		background: transparent;
		color: var(--text);
		cursor: pointer;
	}
	.theme:hover {
		background: var(--border);
	}
</style>
