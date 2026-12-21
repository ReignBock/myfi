<script lang="ts">
	import type { Snippet } from 'svelte';
	import { tagHelp } from '#lib/tagHelp.ts';
	import HelpTip from './HelpTip.svelte';

	// A tag (children) that says what it means when hovered, focused or
	// tapped, when tagHelp has words for it. Otherwise only the tag.
	let { tag, children }: { tag: string; children: Snippet } = $props();
	const parts = $derived(tagHelp(tag));
</script>

{#if parts}<HelpTip label={tag} {parts}>
		{@render children()}
	</HelpTip>{:else}{@render children()}{/if}
