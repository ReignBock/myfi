<script lang="ts" module>
	/** An account's due date to take Paid another way back from. */
	export type MarkedDue = {
		accountId: number;
		dueOn: string;
		payoff?: boolean;
		promotionId?: number;
	};
</script>

<script lang="ts">
	import { api, call } from '#lib/api/client.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { moveLines } from '#lib/promoPlan.ts';
	import ConfirmDialog from './ConfirmDialog.svelte';

	// Takes Paid another way back from a due date of an account. When that makes a payment
	// count for another due date, it asks first and names the payment. The server says which
	// ones move.
	let {
		onundone,
		onfailed,
		onclose
	}: {
		/** Runs after a confirmed undo, while the question still shows. */
		onundone: () => Promise<unknown>;
		/** Gives what to say of a confirmed undo that failed, or nothing when the page has said it. */
		onfailed: (err: unknown) => string | undefined | Promise<string | undefined>;
		/** Runs after the question closed. returned says whether focus went back to the button. */
		onclose?: (returned: boolean) => void;
	} = $props();

	let dialog = $state<ConfirmDialog>();
	let asked = $state<MarkedDue | null>(null);
	let lines = $state<string[]>([]);

	function params(d: MarkedDue) {
		return {
			path: { accountId: d.accountId, dueOn: d.dueOn },
			query: d.payoff ? { payoff: true, promotionId: d.promotionId } : {}
		};
	}

	/** Undoes the mark and returns true, or asks first and returns false. */
	export async function undo(d: MarkedDue, from: HTMLElement): Promise<boolean> {
		const moves = await call(
			api.GET('/accounts/{accountId}/handled/{dueOn}', { params: params(d) })
		);
		if (moves.length === 0) {
			await call(api.DELETE('/accounts/{accountId}/handled/{dueOn}', { params: params(d) }));
			return true;
		}
		asked = d;
		lines = moveLines(moves);
		await dialog?.show(from);
		return false;
	}

	async function confirm(): Promise<string | void> {
		if (!asked) return;
		try {
			await call(api.DELETE('/accounts/{accountId}/handled/{dueOn}', { params: params(asked) }));
		} catch (e) {
			return onfailed(e);
		}
		await onundone();
	}
</script>

<ConfirmDialog
	bind:this={dialog}
	title="Undo Paid another way?"
	confirmLabel="Undo"
	busyLabel="Undoing"
	about={asked ? formatDate(asked.dueOn) : undefined}
	onconfirm={confirm}
	{onclose}
>
	{#snippet body()}
		{#each lines as line (line)}
			<p>{line}</p>
		{/each}
	{/snippet}
</ConfirmDialog>
