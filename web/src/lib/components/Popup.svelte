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
	// anything else sits in <div class="menu-body">. A menu takes a heading,
	// what it is about (the account, the row): it shows on the X's line, with
	// a divider under it, and the choices are full-width rows below.
	let {
		label,
		heading,
		wide = false,
		onclose,
		children
	}: {
		label: string;
		/** A menu's title, beside the X. */
		heading?: string;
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

	export function isOpen(): boolean {
		return dialog?.open ?? false;
	}

	/** Moves the focus to the popup itself, when the control that had it goes away. */
	export function focus() {
		dialog?.focus();
	}
</script>

<!-- A click on the shade around the popup lands on the dialog itself and closes it. -->
<dialog
	class={['popup', { wide }]}
	aria-label={label}
	tabindex="-1"
	bind:this={dialog}
	onclick={(e) => {
		if (e.target === dialog) dialog?.close();
	}}
	onclose={() => {
		// The event comes after the close: by now the popup may be open again.
		if (dialog?.open) return;
		watch?.disconnect();
		watch = null;
		onclose?.();
	}}
>
	<div class="scroll">
		{@render children()}
	</div>
	{#if heading}
		<div class="head">
			<p class="heading">{heading}</p>
			<CloseButton onclick={() => dialog?.close()} />
		</div>
	{:else}
		<div class="close">
			<CloseButton onclick={() => dialog?.close()} />
		</div>
	{/if}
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
	/* A menu's heading and its X share the top line, shown first though it
	   comes last in the markup. */
	.head {
		display: flex;
		order: -1;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-1) var(--space-1) var(--space-1) var(--space-3);
		border-bottom: 1px solid var(--border);
	}
	.heading {
		margin: 0;
		overflow: hidden;
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	/* A menu's choices: one list of full-width rows, lit on hover and focus. */
	.popup :global(.menu-list) {
		display: flex;
		flex-direction: column;
		min-width: 240px;
		margin: 0;
		padding: var(--space-1);
		list-style: none;
	}
	.popup :global(.menu-list li) {
		margin: 0;
		padding: 0;
		border: none;
	}
	.popup :global(.menu-list :is(li, .control) > button),
	.popup :global(.menu-list > li > a) {
		display: flex;
		align-items: center;
		width: 100%;
		min-height: 44px;
		padding: var(--space-2) var(--space-3);
		border: none;
		border-radius: var(--radius);
		background: transparent;
		color: var(--text);
		font: inherit;
		font-size: var(--text-sm);
		font-weight: 500;
		text-align: left;
		text-decoration: none;
		white-space: nowrap;
		cursor: pointer;
	}
	.popup :global(.menu-list :is(li, .control) > button:hover:not(:disabled)),
	.popup :global(.menu-list > li > a:hover),
	.popup :global(.menu-list :is(li, .control) > button:focus-visible),
	.popup :global(.menu-list > li > a:focus-visible) {
		background: var(--surface2);
	}
	.popup :global(.menu-list :is(li, .control) > button:disabled) {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.popup :global(.menu-body) {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-3);
		padding: calc(var(--space-2) + var(--space-1)) var(--space-4) var(--space-4);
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
