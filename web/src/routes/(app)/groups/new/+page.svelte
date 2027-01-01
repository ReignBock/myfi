<script lang="ts">
	import { tick } from 'svelte';
	import { goto, invalidateAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import Button from '#lib/components/Button.svelte';
	import Field from '#lib/components/Field.svelte';
	import Page from '#lib/components/Page.svelte';
	import { maxName, nameError } from '#lib/groupSettings.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { onScreen } from '#lib/onScreen.ts';

	let name = $state('');
	let error = $state('');
	let saving = $state(false);
	const here = onScreen();
	const late = lateAnswers();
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
			if (here()) await goto(resolve('/(app)/groups/[id]/settings', { id: String(group.id) }));
		} catch (err) {
			const text =
				err instanceof ApiError && err.status === 422
					? (err.problem.detail ?? err.problem.title)
					: 'The group could not be created. Try again.';
			if (late.said(text, name.trim())) return;
			error = text;
			await tick();
			formEl?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
		} finally {
			saving = false;
		}
	}
</script>

<Page title="New group">
	<form novalidate onsubmit={create} aria-busy={saving} bind:this={formEl}>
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
</Page>

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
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
