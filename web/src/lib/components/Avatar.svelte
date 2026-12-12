<script lang="ts">
	let { name, picture }: { name: string; picture?: string | null } = $props();

	let failed = $state(false);

	// Two letters: first and last word, or the first two letters of a single name.
	const initials = $derived.by(() => {
		const words = name.trim().split(/\s+/).filter(Boolean);
		const first = words[0] ?? '';
		const last = words.length > 1 ? words[words.length - 1]! : '';
		return (words.length > 1 ? first.charAt(0) + last.charAt(0) : first.slice(0, 2)).toUpperCase();
	});
</script>

{#if picture && !failed}
	<img class="avatar" src={picture} alt={name} onerror={() => (failed = true)} />
{:else}
	<span class="avatar" role="img" aria-label={name}>{initials}</span>
{/if}

<style>
	.avatar {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: var(--space-5);
		height: var(--space-5);
		border-radius: 50%;
		background: var(--surface2);
		color: var(--text);
		font-size: var(--text-xs);
		font-weight: 600;
		object-fit: cover;
	}
</style>
