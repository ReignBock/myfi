<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import { billHref, entryHref } from '#lib/hrefs.ts';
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
		if (suggestion.billId != null) return billHref(suggestion.billId, suggestion.scheduledOn);
		if (suggestion.groupId == null || suggestion.entryId == null) return null;
		return entryHref(suggestion.groupId, suggestion.entryId);
	});
</script>

{q.before}{#if href}<a class="target" {href}>{q.name}</a>{:else}<span class="target">
		{q.name}
	</span>{/if}{q.after}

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
