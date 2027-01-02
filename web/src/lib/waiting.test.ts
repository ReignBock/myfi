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

// The background client answers each path from this table.
let answers: Record<string, () => Promise<unknown>>;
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
	answers = {
		'/suggestions': async () => [],
		'/attention': async () => ({ items: [], incomplete: false })
	};
	background.mockImplementation((path: string) => answers[path]!());
});

describe('refreshWaiting', () => {
	it('reads in the background, never through the page client', async () => {
		const w = await import('./waiting.svelte.ts');
		answers['/suggestions'] = async () => list(2);
		await w.refreshWaiting();
		expect(w.waitingCount()).toBe(2);
		expect(background).toHaveBeenCalledWith('/suggestions');
		expect(page).not.toHaveBeenCalled();
	});

	it('never lets an older answer overwrite a newer one', async () => {
		const w = await import('./waiting.svelte.ts');
		const first = later<unknown>();
		const second = later<unknown>();
		const reads = [first.p, second.p];
		answers['/suggestions'] = () => reads.shift()!;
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
		answers['/suggestions'] = () => read.p;
		const a = w.refreshWaiting();
		w.setWaiting(list(0));
		read.resolve(list(3));
		await a;
		expect(w.waitingCount()).toBe(0);
	});
});

describe('alerts and warnings', () => {
	it('count with the links, and the alerts apart', async () => {
		const w = await import('./waiting.svelte.ts');
		answers['/suggestions'] = async () => list(2);
		answers['/attention'] = async () => ({
			items: [{ level: 'alert' }, { level: 'warning' }, { level: 'warning' }],
			incomplete: false
		});
		await w.refreshWaiting();
		expect([w.waitingCount(), w.alertCount()]).toEqual([5, 1]);
		w.setAttention([{ level: 'warning' }]);
		expect([w.waitingCount(), w.alertCount()]).toEqual([3, 0]);
	});

	it('keeps the last number of a list that fails to load', async () => {
		const w = await import('./waiting.svelte.ts');
		w.setAttention([{ level: 'alert' }]);
		answers['/suggestions'] = async () => list(1);
		answers['/attention'] = () => Promise.reject(new Error('offline'));
		await w.refreshWaiting();
		expect([w.waitingCount(), w.alertCount()]).toEqual([2, 1]);
	});

	it('names the count for screen readers', async () => {
		const { waitingLabel } = await import('./waiting.svelte.ts');
		expect(waitingLabel(3, 0)).toBe('3 waiting');
		expect(waitingLabel(3, 1)).toBe('3 waiting, 1 alert');
		expect(waitingLabel(3, 2)).toBe('3 waiting, 2 alerts');
	});
});

describe('readsWaiting', () => {
	it('reads on every page but the ones that read the list themselves', async () => {
		const { readsWaiting } = await import('./waiting.svelte.ts');
		expect(readsWaiting('/accounts')).toBe(true);
		expect(readsWaiting('/splits')).toBe(true);
		expect(readsWaiting('/overview')).toBe(false);
		expect(readsWaiting('/suggestions')).toBe(false);
	});
});
