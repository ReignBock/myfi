import { beforeEach, describe, expect, it, vi } from 'vitest';

const me = {
	kind: 'person',
	person: { id: 1, name: 'Jordan' },
	timeZone: 'UTC',
	today: '2026-12-11'
};

// The client is replaced: openapi-fetch cannot build a relative URL in Node.
const get = vi.fn();
vi.mock('./api/client.ts', () => ({
	api: { GET: (...args: unknown[]) => get(...args) },
	call: async (p: Promise<{ data?: unknown; response: { ok: boolean } }>) => {
		const { data, response } = await p;
		if (!response.ok) throw new Error('Unavailable');
		return data;
	}
}));

const ok = () => Promise.resolve({ data: me, response: { ok: true } });
const unavailable = () => Promise.resolve({ response: { ok: false } });

beforeEach(() => {
	vi.resetModules();
	vi.unstubAllGlobals();
	get.mockReset();
});

describe('loadMe', () => {
	it('asks once and shares the answer', async () => {
		get.mockImplementation(ok);
		const { loadMe } = await import('./session.ts');
		const [a, b] = await Promise.all([loadMe(), loadMe()]);
		expect(a).toEqual(me);
		expect(b).toBe(a);
		expect(get).toHaveBeenCalledTimes(1);
	});

	it('does not cache a failed load', async () => {
		get.mockImplementationOnce(unavailable).mockImplementationOnce(ok);
		const { loadMe } = await import('./session.ts');
		await expect(loadMe()).rejects.toThrow('Unavailable');
		await expect(loadMe()).resolves.toEqual(me);
		expect(get).toHaveBeenCalledTimes(2);
	});
});

describe('signOut', () => {
	it('posts the logout, runs the cleanups, then loads the landing page', async () => {
		const order: string[] = [];
		vi.stubGlobal(
			'fetch',
			vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
				order.push(`${init?.method} ${String(input)}`);
				return new Response(null, { status: 204 });
			})
		);
		vi.stubGlobal('location', { assign: (to: string) => order.push(`assign ${to}`) });
		const { signOut, onSignOut } = await import('./session.ts');
		onSignOut(async () => {
			order.push('cleanup');
		});
		await signOut();
		expect(order).toEqual(['POST /auth/logout', 'cleanup', 'assign /']);
	});

	it('forgets the cached /me', async () => {
		get.mockImplementation(ok);
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(null, { status: 204 }))
		);
		vi.stubGlobal('location', { assign: () => {} });
		const { loadMe, signOut } = await import('./session.ts');
		await loadMe();
		await signOut();
		await loadMe();
		expect(get).toHaveBeenCalledTimes(2);
	});
});
