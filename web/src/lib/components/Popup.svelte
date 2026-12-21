<script lang="ts">
	import type { Snippet } from 'svelte';
	import { fitTop, popupPosition } from '#lib/popup.ts';
	import CloseButton from './CloseButton.svelte';

	// A popup: one native dialog over a shade on the page. It drops down from
	// under the button that opened it (popupPosition), set through the style
	// object because the page allows no inline style attributes. Escape, a
	// click on the shade, or the X closes it. Its content scrolls inside it,
	// so the X at its top right stays in view. The X comes last in the
	// markup, so the popup's first control still takes the focus.
	//
	// Inside, a list of choices is <ul class="menu-list"> of buttons, and
	// anything else sits in <div class="menu-body">.
	let {
		label,
		wide = false,
		onclose,
		children
	}: {
		label: string;
		/** Wider, for a history or a form with several fields. */
		wide?: boolean;
		onclose?: () => void;
		children: Snippet;
	} = $props();

	let dialog = $state<HTMLDialogElement>();

	// Where the popup drops from, and a watch on its size: content that grows
	// after it opens (a form chosen from a menu) moves it up to stay in view.
	let baseTop = 0;
	let watch: ResizeObserver | null = null;

	function fit() {
		if (dialog) dialog.style.top = `${fitTop(baseTop, dialog.offsetHeight, window.innerHeight)}px`;
	}

	/** Opens the popup under from. */
	export function open(from: HTMLElement) {
		if (!dialog) return;
		const p = popupPosition(from.getBoundingClientRect(), document.documentElement.clientWidth);
		baseTop = p.top;
		dialog.style.right = `${p.right}px`;
		dialog.style.maxWidth = `${p.maxWidth}px`;
		if (!dialog.open) dialog.showModal();
		fit();
		if (!watch) {
			watch = new ResizeObserver(fit);
			watch.observe(dialog);
		}
	}

	export function close() {
		dialog?.close();
	}

	/** Moves the focus to the popup itself, when the control that had it goes away. */
	export function focus() {
		dialog?.focus();
	}
</script>

<!-- A click on the shade around the popup lands on the dialog itself and closes it. -->
<dialog
	class="popup"
	class:wide
	aria-label={label}
	tabindex="-1"
	bind:this={dialog}
	onclick={(e) => {
		if (e.target === dialog) dialog?.close();
	}}
	onclose={() => {
		watch?.disconnect();
		watch = null;
		onclose?.();
	}}
>
	<div class="scroll">
		{@render children()}
	</div>
	<div class="close">
		<CloseButton onclick={() => dialog?.close()} />
	</div>
</dialog>

<style>
	.popup {
		position: fixed;
		inset: var(--space-4) var(--space-4) auto auto;
		margin: 0;
		padding: 0;
		width: min(480px, calc(100vw - 2 * var(--space-4)));
		max-width: none;
		overflow: hidden;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		box-shadow: 0 8px 24px rgb(0 0 0 / 0.25);
	}
	.popup.wide {
		width: min(720px, calc(100vw - 2 * var(--space-4)));
	}
	.popup:has(:global(.menu-list)) {
		width: auto;
	}
	.popup[open] {
		display: flex;
		flex-direction: column;
	}
	.popup::backdrop {
		background: rgb(0 0 0 / 0.45);
	}
	.scroll {
		max-height: calc(100vh - 2 * var(--space-4) - 72px);
		overflow-y: auto;
	}
	.close {
		position: absolute;
		top: var(--space-1);
		right: var(--space-1);
	}
	/* A strip at the top of the content keeps the X clear of it. Choices
	   look like secondary buttons, so the borderless X reads as the way out. */
	.popup :global(.menu-list) {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: 0;
		padding: calc(var(--space-5) + var(--space-3)) var(--space-3) var(--space-3);
		list-style: none;
	}
	.popup :global(.menu-list li) {
		margin: 0;
		padding: 0;
		border: none;
	}
	.popup :global(.menu-list button),
	.popup :global(.menu-list a) {
		display: flex;
		align-items: center;
		width: 100%;
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface2);
		color: var(--text);
		font: inherit;
		font-size: var(--text-sm);
		font-weight: 600;
		text-decoration: none;
		white-space: nowrap;
		cursor: pointer;
	}
	.popup :global(.menu-list button:hover),
	.popup :global(.menu-list a:hover) {
		background: var(--border);
	}
	.popup :global(.menu-list button:disabled) {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.popup :global(.menu-body) {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-3);
		padding: calc(var(--space-5) + var(--space-3)) var(--space-4) var(--space-4);
	}
	/* On a phone the popup takes the screen less a small margin, and its
	   content sits closer to the edge, so a row of buttons fits. */
	@media (max-width: 767px) {
		.popup,
		.popup.wide {
			width: calc(100vw - 2 * var(--space-3));
		}
		.popup :global(.menu-body) {
			padding-right: var(--space-2);
			padding-left: var(--space-2);
		}
	}
</style>
