import { beforeEach, describe, expect, it, vi } from 'vitest';

// The sidebar's read goes through the background client, never the page
// client whose answers drive the offline banner.
const background = vi.fn();
const page = vi.fn();
vi.mock('./api/client.ts', () => ({
	backgroundApi: { GET: (...a: unknown[]) => background(...a) },
	api: { GET: (...a: unknown[]) => page(...a) },
	call: (p: Promise<unknown>) => p
}));

const list = (n: number) => Array.from({ length: n }, (_, i) => ({ transactionId: i + 1 }));

/** A promise and the function that settles it. */
function later<T>() {
	let resolve!: (v: T) => void;
	const p = new Promise<T>((r) => (resolve = r));
	return { p, resolve };
}

beforeEach(() => {
	vi.resetModules();
	background.mockReset();
	page.mockReset();
});

describe('refreshWaiting', () => {
	it('reads in the background, never through the page client', async () => {
		const w = await import('./waiting.svelte.ts');
		background.mockResolvedValue(list(2));
		await w.refreshWaiting();
		expect(w.waitingCount()).toBe(2);
		expect(background).toHaveBeenCalledWith('/suggestions');
		expect(page).not.toHaveBeenCalled();
	});

	it('never lets an older answer overwrite a newer one', async () => {
		const w = await import('./waiting.svelte.ts');
		const first = later<unknown>();
		const second = later<unknown>();
		background.mockReturnValueOnce(first.p).mockReturnValueOnce(second.p);
		const a = w.refreshWaiting();
		const b = w.refreshWaiting();
		second.resolve(list(1));
		await b;
		first.resolve(list(5));
		await a;
		expect(w.waitingCount()).toBe(1);
	});

	it('keeps a count a page set after the read started', async () => {
		const w = await import('./waiting.svelte.ts');
		const read = later<unknown>();
		background.mockReturnValueOnce(read.p);
		const a = w.refreshWaiting();
		w.setWaiting(list(0));
		read.resolve(list(3));
		await a;
		expect(w.waitingCount()).toBe(0);
	});
});

describe('sidebarReadsWaiting', () => {
	it('reads only on wide screens, and not where the page reads the list', async () => {
		const { sidebarReadsWaiting } = await import('./waiting.svelte.ts');
		expect(sidebarReadsWaiting('/splits', true)).toBe(true);
		expect(sidebarReadsWaiting('/splits', false)).toBe(false);
		expect(sidebarReadsWaiting('/overview', true)).toBe(false);
		expect(sidebarReadsWaiting('/suggestions', true)).toBe(false);
	});
});
