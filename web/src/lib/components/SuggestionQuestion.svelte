<script lang="ts">
	import { resolve } from '$app/paths';
	import type { components } from '#lib/api/schema.d.ts';
	import { questionParts } from '#lib/suggestions.ts';

	// The question a suggestion asks, such as "Is this your City Electric
	// bill?". The target's name is set apart, so it never reads as part of the
	// sentence. A bill's name opens the bill, and the name of a split made on a
	// transaction opens that split.
	let {
		suggestion
	}: {
		suggestion: Pick<
			components['schemas']['Suggestion'],
			'targetKind' | 'targetId' | 'targetName' | 'groupId' | 'billId'
		>;
	} = $props();

	const q = $derived(questionParts(suggestion));
	const href = $derived.by(() => {
		if (suggestion.targetKind !== 'bill') return null;
		if (suggestion.billId != null)
			return resolve('/(app)/bills/[id]', { id: String(suggestion.billId) });
		if (suggestion.groupId == null) return null;
		const id = String(suggestion.targetId);
		return `${resolve('/(app)/splits/entries/[id]', { id })}?group=${suggestion.groupId}`;
	});
</script>

<!-- eslint-disable svelte/no-navigation-without-resolve -- href is resolved above -->
{q.before}{#if href}<a class="target" {href}>{q.name}</a>{:else}<span class="target">
		{q.name}
	</span>{/if}{q.after}

<!-- eslint-enable svelte/no-navigation-without-resolve -->

<style>
	.target {
		color: var(--accent);
		font-weight: 600;
	}
	/* A table's own links are plain text. This one looks like a link. */
	:global(table.data td.desc) a.target {
		color: var(--accent);
		font-weight: 600;
		text-decoration: underline;
	}
</style>
