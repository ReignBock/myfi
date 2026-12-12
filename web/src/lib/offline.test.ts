import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

beforeEach(() => {
	vi.resetModules();
});

afterEach(() => {
	vi.unstubAllGlobals();
});

function answer(status: number, savedAt?: string) {
	const headers = new Headers();
	if (savedAt) headers.set('X-Myfi-Saved-At', savedAt);
	return new Response(null, { status, headers });
}

describe('online', () => {
	it('starts from navigator.onLine and follows the online and offline events', async () => {
		const listeners = new Map<string, () => void>();
		vi.stubGlobal('navigator', { onLine: false });
		vi.stubGlobal('addEventListener', (type: string, fn: () => void) => listeners.set(type, fn));
		vi.stubGlobal('removeEventListener', (type: string) => listeners.delete(type));
		const { online } = await import('./offline.ts');

		const seen: boolean[] = [];
		const stop = online.subscribe((v) => seen.push(v));
		listeners.get('online')?.();
		listeners.get('offline')?.();
		stop();
		expect(seen).toEqual([false, true, false]);
		expect(listeners.size).toBe(0);
	});
});

describe('savedAt', () => {
	it('takes the time of a saved answer', async () => {
		const { savedAt, noteAnswer } = await import('./offline.ts');
		noteAnswer(answer(200, '2026-12-12T15:42:00.000Z'));
		expect(get(savedAt)).toEqual(new Date('2026-12-12T15:42:00.000Z'));
	});

	it('keeps the oldest time while saved answers are shown', async () => {
		const { savedAt, noteAnswer } = await import('./offline.ts');
		noteAnswer(answer(200, '2026-12-12T15:42:00.000Z'));
		noteAnswer(answer(200, '2026-12-12T16:00:00.000Z'));
		noteAnswer(answer(200, '2026-12-12T15:00:00.000Z'));
		expect(get(savedAt)).toEqual(new Date('2026-12-12T15:00:00.000Z'));
	});

	it('clears on a live 2xx answer and keeps through an error answer', async () => {
		const { savedAt, noteAnswer } = await import('./offline.ts');
		noteAnswer(answer(200, '2026-12-12T15:42:00.000Z'));
		noteAnswer(answer(503));
		expect(get(savedAt)).not.toBeNull();
		noteAnswer(answer(200));
		expect(get(savedAt)).toBeNull();
	});

	it('ignores a header that is not a time', async () => {
		const { savedAt, noteAnswer } = await import('./offline.ts');
		noteAnswer(answer(200, 'yesterday'));
		expect(get(savedAt)).toBeNull();
	});
});

describe('formatSavedTime', () => {
	it('shows the hour and minute in the install time zone', async () => {
		const { formatSavedTime } = await import('./offline.ts');
		const t = new Date('2026-12-12T21:42:00Z');
		expect(formatSavedTime(t, 'America/Chicago')).toBe('3:42 PM');
		expect(formatSavedTime(t, 'UTC')).toBe('9:42 PM');
	});
});

describe('clearOfflineData', () => {
	it('deletes the saved answers and forgets the saved time', async () => {
		const del = vi.fn(async () => true);
		vi.stubGlobal('caches', { delete: del });
		const { savedAt, noteAnswer, clearOfflineData } = await import('./offline.ts');
		noteAnswer(answer(200, '2026-12-12T15:42:00.000Z'));
		await clearOfflineData();
		expect(del).toHaveBeenCalledWith('myfi-api');
		expect(get(savedAt)).toBeNull();
	});

	it('does nothing without the Cache API', async () => {
		const { clearOfflineData } = await import('./offline.ts');
		await expect(clearOfflineData()).resolves.toBeUndefined();
	});
});
