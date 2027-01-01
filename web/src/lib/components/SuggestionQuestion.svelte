<script lang="ts">
	import { resolve } from '$app/paths';
	import type { components } from '#lib/api/schema.d.ts';
	import { entryQuery } from '#lib/splitEntry.ts';
	import { questionParts } from '#lib/suggestions.ts';

	// The question a suggestion asks, such as "Is this your City Electric
	// bill?". The target's name is set apart, so it never reads as part of the
	// sentence. A bill's name opens the bill, on the due date. A payment in a group
	// whose bill the person cannot open opens on Splits.
	let {
		suggestion
	}: {
		suggestion: Pick<
			components['schemas']['Suggestion'],
			'targetKind' | 'targetName' | 'linked' | 'groupId' | 'billId' | 'scheduledOn' | 'entryId'
		>;
	} = $props();

	const q = $derived(questionParts(suggestion));
	const href = $derived.by(() => {
		if (suggestion.targetKind !== 'bill') return null;
		if (suggestion.billId != null)
			return `${resolve('/(app)/bills/[id]', { id: String(suggestion.billId) })}?due=${suggestion.scheduledOn}`;
		if (suggestion.groupId == null || suggestion.entryId == null) return null;
		return resolve(`/(app)/splits?${entryQuery(suggestion.groupId, suggestion.entryId)}`);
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
