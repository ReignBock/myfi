<script lang="ts">
	import { resolve } from '$app/paths';
	import type { components } from '#lib/api/schema.d.ts';
	import { questionParts } from '#lib/suggestions.ts';

	// The question a suggestion asks, such as "Is this your City Electric
	// bill?". The target's name is set apart, so it never reads as part of the
	// sentence. A bill's name opens the bill.
	let {
		suggestion
	}: {
		suggestion: Pick<
			components['schemas']['Suggestion'],
			'targetKind' | 'targetId' | 'targetName' | 'groupId'
		>;
	} = $props();

	const q = $derived(questionParts(suggestion));
</script>

{q.before}{#if suggestion.targetKind === 'bill' && suggestion.groupId != null}<a
		class="target"
		href="{resolve('/(app)/bills/[id]', {
			id: String(suggestion.targetId)
		})}?group={suggestion.groupId}"
	>
		{q.name}
	</a>{:else}<span class="target">{q.name}</span>{/if}{q.after}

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
