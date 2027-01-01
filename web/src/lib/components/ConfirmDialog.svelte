<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import { onScreen } from '#lib/onScreen.ts';
	import { note } from '#lib/notice.svelte.ts';
	import Button from './Button.svelte';
	import CloseButton from './CloseButton.svelte';

	// A modal that asks before an action. The parent sets what the dialog is
	// about, then calls show with the button that opened it. onconfirm runs the
	// action: it returns nothing to close the dialog, or a message to show in
	// it. Cancel and the X do nothing while the action runs. Escape twice can still
	// close it, and the person can leave: the page's notice then says the message,
	// after about. The X comes last, so showModal still focuses Cancel.
	let {
		title,
		confirmLabel,
		busyLabel,
		about,
		body,
		validate,
		onconfirm,
		onclose
	}: {
		title: string;
		confirmLabel: string;
		/** The confirm button's text while the action runs, like "Deleting". */
		busyLabel: string;
		/** What the action changes, by name. Undefined only while the dialog is about nothing yet. */
		about: string | undefined;
		body?: Snippet;
		/** Runs before onconfirm. Returning false keeps the dialog open and skips the action. */
		validate?: () => boolean;
		onconfirm: () => Promise<string | void>;
		/** Runs after the dialog closed. returned says whether focus went back to the opener. */
		onclose?: (returned: boolean) => void;
	} = $props();

	const uid = $props.id();

	let dialog = $state<HTMLDialogElement>();
	let opener: HTMLElement | null = null;
	let open = $state(false);
	let busy = $state(false);
	let error = $state('');
	// Goes up with each opening. The answer of an older one leaves this one alone.
	let opening = 0;
	const here = onScreen();

	/** Opens the dialog. Focus returns to opener when it closes. */
	export async function show(from?: HTMLElement | null) {
		opener = from ?? null;
		error = '';
		busy = false;
		opening++;
		open = true;
		// Render the content first, so showModal focuses Cancel.
		await tick();
		dialog?.showModal();
	}

	/** Closes the dialog, unless the action is running. */
	export function close() {
		if (!busy) dialog?.close();
	}

	function closed() {
		if (dialog?.open) return;
		open = false;
		const returned = !!opener?.isConnected;
		if (returned) opener!.focus();
		onclose?.(returned);
	}

	async function confirm() {
		if (busy) return;
		if (validate && !validate()) return;
		busy = true;
		error = '';
		const [mine, name] = [opening, about];
		const shown = () => mine === opening && !!dialog?.open;
		try {
			const message = await onconfirm();
			if (message && !(shown() && here())) note(name ? `${name}: ${message}` : message);
			else if (!shown()) return;
			else if (message) error = message;
			else dialog?.close();
		} finally {
			if (mine === opening) busy = false;
		}
	}
</script>

<dialog
	bind:this={dialog}
	aria-labelledby="{uid}-title"
	onclose={closed}
	oncancel={(e) => {
		if (busy) e.preventDefault();
	}}
>
	{#if open}
		<h2 id="{uid}-title">{title}</h2>
		{@render body?.()}
		{#if error}
			<p class="error" role="alert">{error}</p>
		{/if}
		<div class="buttons">
			<Button variant="secondary" disabled={busy} onclick={() => dialog?.close()}>Cancel</Button>
			<Button needsConnection disabled={busy} onclick={confirm}>
				{busy ? busyLabel : confirmLabel}
			</Button>
		</div>
		<div class="close">
			<CloseButton disabled={busy} onclick={() => dialog?.close()} />
		</div>
	{/if}
</dialog>

<style>
	dialog {
		width: min(400px, calc(100vw - 2 * var(--space-3)));
		padding: var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		overflow-wrap: anywhere;
	}
	/* The title stays clear of the X at the top right. */
	h2 {
		padding-right: var(--space-5);
	}
	.close {
		position: absolute;
		top: var(--space-1);
		right: var(--space-1);
	}
	dialog::backdrop {
		background: rgb(0 0 0 / 0.6);
	}
	dialog > :global(p) {
		margin: var(--space-3) 0 0;
	}
	.error {
		color: var(--attention);
	}
	.buttons {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
</style>
