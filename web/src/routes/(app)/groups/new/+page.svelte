<script lang="ts">
	import { tick } from 'svelte';
	import { goto, invalidateAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import Field from '#lib/components/Field.svelte';
	import { maxName, nameError } from '#lib/groupSettings.ts';

	let name = $state('');
	let error = $state('');
	let saving = $state(false);
	let formEl = $state<HTMLElement>();

	async function create(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		error = nameError(name) ?? '';
		if (error) {
			await tick();
			formEl?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
			return;
		}
		saving = true;
		try {
			const group = await call(api.POST('/groups', { body: { name: name.trim() } }));
			// The sidebar and Splits list the new group.
			await invalidateAll();
			await goto(resolve('/(app)/groups/[id]/settings', { id: String(group.id) }));
		} catch (err) {
			error =
				err instanceof ApiError && err.status === 422
					? (err.problem.detail ?? err.problem.title)
					: 'The group could not be created. Try again.';
			await tick();
			formEl?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
		} finally {
			saving = false;
		}
	}
</script>

<h1>New group</h1>
<Card>
	<form novalidate onsubmit={create} aria-busy={saving} bind:this={formEl}>
		<p class="muted">
			You are the first member. Add the others, the bill types, and recurring bills next.
		</p>
		<Field label="Group name" {error}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					autocomplete="off"
					maxlength={maxName}
					bind:value={name}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<div class="actions">
			<Button type="submit" needsConnection disabled={saving}>
				{saving ? 'Creating' : 'Create'}
			</Button>
		</div>
	</form>
</Card>

<style>
	h1 {
		margin-bottom: var(--space-3);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.actions {
		display: flex;
		justify-content: flex-end;
	}
	@media (min-width: 768px) {
		form {
			max-width: 480px;
		}
	}
</style>
