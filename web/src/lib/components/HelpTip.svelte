<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HelpPart } from '#lib/account.ts';

	// A "?" beside a control that says what it does. Hovering with a mouse or
	// focusing it from the keyboard shows the tip; a click or a tap keeps it
	// open until the next click, a tap elsewhere, or Escape. Escape closes
	// only the tip, not a popup around it. The tip is a popover, so a popup's
	// scrolling never clips it. Parts marked value (names, amounts, dates
	// from the data) show in the accent colour. With children (a tag), the
	// children are the trigger in place of the "?": the tag keeps its look and
	// its name, and the tip is its description. With control (a button that
	// does something else), hovering or focusing the button shows the tip and a
	// click runs the button; the "?" beside it shows only on a touch screen,
	// which has no hover. The button takes the tip's id as its description.
	// inline is for a "?" after
	// words on a line: it does not make the line taller.
	let {
		label,
		parts,
		inline = false,
		children,
		control
	}: {
		label: string;
		parts: HelpPart[];
		inline?: boolean;
		children?: Snippet;
		control?: Snippet<[tipId: string]>;
	} = $props();

	const id = $props.id();
	let button = $state<HTMLButtonElement>();
	let wrapped = $state<HTMLElement>();
	let tip = $state<HTMLElement>();
	let hovering = $state(false);
	let focused = $state(false);
	let pinned = $state(false);
	let leaving: ReturnType<typeof setTimeout> | undefined;
	const shown = $derived(hovering || focused || pinned);

	$effect(() => {
		if (!tip || !button) return;
		if (!shown) {
			if (tip.matches(':popover-open')) tip.hidePopover();
			return;
		}
		if (!tip.matches(':popover-open')) tip.showPopover();
		place(pinned || !wrapped ? button : wrapped, tip);
	});

	// Under the button, centred on it, kept inside the window.
	function place(from: HTMLElement, el: HTMLElement) {
		const r = from.getBoundingClientRect();
		const gap = 8;
		const left = r.left + r.width / 2 - el.offsetWidth / 2;
		el.style.left = `${Math.max(gap, Math.min(left, window.innerWidth - el.offsetWidth - gap))}px`;
		const below = r.bottom + gap;
		el.style.top =
			below + el.offsetHeight > window.innerHeight - gap
				? `${Math.max(gap, r.top - gap - el.offsetHeight)}px`
				: `${below}px`;
	}

	// A tap or click outside closes a pinned tip; some browsers never focus a
	// tapped button, so blur alone would miss it.
	$effect(() => {
		if (!pinned) return;
		const away = (e: PointerEvent) => {
			const t = e.target as Node;
			if (!button?.contains(t) && !tip?.contains(t)) pinned = false;
		};
		document.addEventListener('pointerdown', away, true);
		return () => document.removeEventListener('pointerdown', away, true);
	});

	function enter(e: PointerEvent) {
		if (e.pointerType !== 'mouse') return;
		clearTimeout(leaving);
		hovering = true;
	}
	function leave(e: PointerEvent) {
		if (e.pointerType !== 'mouse') return;
		// A short wait lets the pointer move onto the tip.
		leaving = setTimeout(() => (hovering = false), 150);
	}
	function toggle() {
		if (pinned) {
			pinned = hovering = focused = false;
		} else pinned = true;
	}
	function keydown(e: KeyboardEvent) {
		if (e.key !== 'Escape' || !shown) return;
		e.preventDefault();
		e.stopPropagation();
		pinned = hovering = focused = false;
	}
</script>

<span class={['help-tip', { inline }]}>
	{#if control}
		<span
			class="control"
			role="presentation"
			bind:this={wrapped}
			onpointerenter={enter}
			onpointerleave={leave}
			onfocusin={(e) => (focused = (e.target as HTMLElement).matches(':focus-visible'))}
			onfocusout={() => (focused = false)}
			onclick={() => (hovering = focused = false)}
			onkeydown={keydown}
		>
			{@render control(`${id}-tip`)}
		</span>
	{/if}
	<button
		type="button"
		class={[children ? 'trigger' : 'mark', { touch: control }]}
		aria-label={children ? undefined : `About ${label}`}
		aria-describedby={children ? `${id}-tip` : undefined}
		aria-expanded={children ? undefined : shown}
		aria-controls={children ? undefined : `${id}-tip`}
		bind:this={button}
		onclick={toggle}
		onkeydown={keydown}
		onpointerenter={enter}
		onpointerleave={leave}
		onfocus={() => (focused = !!button?.matches(':focus-visible'))}
		onblur={() => (focused = pinned = false)}
	>
		{#if children}{@render children()}{:else}<span aria-hidden="true">?</span>{/if}
	</button>
	<span
		id="{id}-tip"
		class="tip"
		role="tooltip"
		popover="manual"
		bind:this={tip}
		onpointerenter={enter}
		onpointerleave={leave}
	>
		{#each parts as part, i (i)}<span class={{ value: part.value }}>{part.text}</span>{/each}
	</span>
</span>

<style>
	.help-tip {
		display: inline-flex;
		align-items: center;
		flex: none;
	}
	.inline {
		height: 0;
		/* The circle sits 7px inside its 32px target: 4px after the words. */
		margin: 0 -7px 0 -3px;
		vertical-align: middle;
	}
	.mark {
		display: inline-grid;
		place-items: center;
		width: 32px;
		height: 32px;
		padding: 0;
		border: none;
		border-radius: 50%;
		background: none;
		color: var(--muted);
		cursor: help;
	}
	.control {
		display: inline-flex;
	}
	/* A disabled button takes no pointer events, so its wrapper gets the hover. */
	.control :global(button:disabled) {
		pointer-events: none;
	}
	@media (hover: hover) {
		.touch {
			display: none;
		}
	}
	.mark span {
		display: inline-grid;
		place-items: center;
		width: 18px;
		height: 18px;
		border: 1.5px solid currentColor;
		border-radius: 50%;
		font-size: var(--text-xs);
		font-weight: 700;
		line-height: 1;
	}
	/* A tag as the trigger: no box of its own, so the tag keeps its look. */
	.trigger {
		display: inline-flex;
		align-items: center;
		padding: 0;
		border: none;
		background: none;
		color: inherit;
		font: inherit;
		cursor: help;
	}
	.mark:hover,
	.mark[aria-expanded='true'] {
		color: var(--text);
	}
	.tip {
		position: fixed;
		inset: auto;
		max-width: min(320px, calc(100vw - 16px));
		margin: 0;
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface2);
		box-shadow: 0 8px 24px rgb(0 0 0 / 0.25);
		color: var(--text);
		font-size: var(--text-sm);
		font-weight: 400;
		line-height: 1.45;
		text-align: left;
		/* A tip wraps its own words, even inside a cell that does not. */
		white-space: normal;
	}
	.value {
		color: var(--accent);
		font-weight: 600;
	}
</style>
