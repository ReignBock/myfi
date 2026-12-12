<script lang="ts">
	// A placeholder block while data loads. Set the size with the class prop.
	let { class: className = '' }: { class?: string } = $props();
</script>

<div class="skeleton {className}" aria-hidden="true"></div>

<style>
	.skeleton {
		height: var(--space-3);
		border-radius: var(--radius);
		background: var(--surface2);
		animation: pulse 1.5s ease-in-out infinite;
	}
	@keyframes pulse {
		50% {
			opacity: 0.5;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.skeleton {
			animation: none;
		}
	}
</style>
