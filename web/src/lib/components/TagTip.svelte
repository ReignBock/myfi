<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { TagTone } from '#lib/overview.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { linkHelp, tagHelp, toneHelp } from '#lib/tagHelp.ts';
	import HelpTip from './HelpTip.svelte';

	// A tag (children) that says what it means when hovered, focused or
	// tapped: by its link kind for a Linked to line's tag, by its tone for an
	// account tag, else by its word when tagHelp has words for it. Otherwise
	// only the tag.
	let {
		tag,
		tone,
		link,
		children
	}: {
		tag: string;
		tone?: TagTone;
		link?: components['schemas']['LinkSummary']['kind'];
		children: Snippet;
	} = $props();
	const parts = $derived(link ? linkHelp(link) : tone ? toneHelp(tone) : tagHelp(tag));
</script>

{#if parts}<HelpTip label={tag} {parts}>
		{@render children()}
	</HelpTip>{:else}{@render children()}{/if}
