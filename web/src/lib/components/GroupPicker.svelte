<script lang="ts">
	// Chooses the group on phones, where the sidebar's group links are hidden.
	// It shows only when the person has more than one group.
	let {
		groups,
		current,
		onpick
	}: {
		groups: { id: number; name: string }[];
		current: number;
		onpick: (id: number) => void;
	} = $props();
</script>

{#if groups.length > 1}
	<label class="picker">
		<span>Group</span>
		<select value={current} onchange={(e) => onpick(Number(e.currentTarget.value))}>
			{#each groups as g (g.id)}
				<option value={g.id}>{g.name}</option>
			{/each}
		</select>
	</label>
{/if}

<style>
	.picker {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		margin-bottom: var(--space-3);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	select {
		flex: 1;
		/* Lets a long group name shrink the select instead of widening the page. */
		min-width: 0;
		min-height: 44px;
		padding: var(--space-1) var(--space-2);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		font: inherit;
		font-size: var(--text-sm);
	}
	@media (min-width: 768px) {
		.picker {
			display: none;
		}
	}
</style>
