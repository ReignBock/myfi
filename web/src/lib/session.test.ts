import { beforeEach, describe, expect, it, vi } from 'vitest';

const me = {
	kind: 'person',
	person: { id: 1, name: 'Jordan' },
	timeZone: 'UTC',
	today: '2026-12-11'
};

// The client is replaced: openapi-fetch cannot build a relative URL in Node.
const get = vi.fn();
const called = vi.fn();
vi.mock('./api/client.ts', () => ({
	api: { GET: (...args: unknown[]) => get(...args) },
	call: async (p: Promise<{ data?: unknown; response: { ok: boolean } }>) => {
		called();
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
	called.mockReset();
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

describe('a new service worker takes over', () => {
	/** Gives the page a service worker container, and returns it. */
	function serviceWorker(): EventTarget {
		const container = new EventTarget();
		vi.stubGlobal('navigator', { serviceWorker: container });
		return container;
	}

	it('reads /me again, so the worker knows whose answers it saves', async () => {
		const container = serviceWorker();
		const renamed = { ...me, person: { id: 1, name: 'Jordan Reed' } };
		get.mockImplementationOnce(ok).mockResolvedValueOnce({ data: renamed, response: { ok: true } });
		const { loadMe } = await import('./session.ts');
		await loadMe();
		container.dispatchEvent(new Event('controllerchange'));
		expect(get).toHaveBeenCalledTimes(2);
		await vi.waitFor(async () => expect(await loadMe()).toEqual(renamed));
		expect(get).toHaveBeenCalledTimes(2);
	});

	// A 401 in call() opens the sign-in page, and the person may be typing.
	it.each([
		['the session ended', () => Promise.resolve({ response: { ok: false, status: 401 } })],
		['the connection is lost', () => Promise.reject(new TypeError('Failed to fetch'))]
	])('keeps the answer it has when %s, and does not open sign-in', async (_, answer) => {
		const container = serviceWorker();
		get.mockImplementationOnce(ok).mockImplementationOnce(answer);
		const { loadMe } = await import('./session.ts');
		await loadMe();
		container.dispatchEvent(new Event('controllerchange'));
		await new Promise((done) => setTimeout(done));
		await expect(loadMe()).resolves.toEqual(me);
		expect(get).toHaveBeenCalledTimes(2);
		expect(called).toHaveBeenCalledTimes(1);
	});

	it('keeps nothing once the person signed out', async () => {
		const container = serviceWorker();
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(null, { status: 204 }))
		);
		vi.stubGlobal('location', { assign: () => {} });
		let arrive: (answer: unknown) => void = () => {};
		get
			.mockImplementationOnce(ok)
			.mockImplementationOnce(() => new Promise((done) => (arrive = done)))
			.mockImplementationOnce(unavailable);
		const { loadMe, signOut } = await import('./session.ts');
		await loadMe();
		container.dispatchEvent(new Event('controllerchange'));
		await signOut();
		arrive(await ok());
		await new Promise((done) => setTimeout(done));
		await expect(loadMe()).rejects.toThrow('Unavailable');
	});

	it('reads nothing on a page that never read /me', async () => {
		const container = serviceWorker();
		get.mockImplementation(unavailable);
		const { loadMe } = await import('./session.ts');
		container.dispatchEvent(new Event('controllerchange'));
		expect(get).not.toHaveBeenCalled();
		await expect(loadMe()).rejects.toThrow('Unavailable');
		container.dispatchEvent(new Event('controllerchange'));
		expect(get).toHaveBeenCalledTimes(1);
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

describe('signOut and offline data', () => {
	it('deletes the saved API answers before the logout and again before the landing page', async () => {
		const order: string[] = [];
		vi.stubGlobal(
			'fetch',
			vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
				order.push(`${init?.method} ${String(input)}`);
				return new Response(null, { status: 204 });
			})
		);
		vi.stubGlobal('caches', {
			delete: vi.fn(async (name: string) => {
				order.push(`delete ${name}`);
				return true;
			})
		});
		vi.stubGlobal('location', { assign: (to: string) => order.push(`assign ${to}`) });
		const { signOut } = await import('./session.ts');
		await signOut();
		expect(order).toEqual(['delete myfi-api', 'POST /auth/logout', 'delete myfi-api', 'assign /']);
	});
});

describe('signOut failures', () => {
	it('still navigates when a cleanup throws', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(null, { status: 204 }))
		);
		const assign = vi.fn();
		vi.stubGlobal('location', { assign });
		const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
		const { signOut, onSignOut } = await import('./session.ts');
		const second = vi.fn();
		onSignOut(() => {
			throw new Error('cache is locked');
		});
		onSignOut(second);
		await signOut();
		expect(second).toHaveBeenCalled();
		expect(warn).toHaveBeenCalled();
		expect(assign).toHaveBeenCalledWith('/');
	});

	it('rejects without navigating or cleaning up on a 403', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(null, { status: 403 }))
		);
		const assign = vi.fn();
		vi.stubGlobal('location', { assign });
		const { signOut, onSignOut } = await import('./session.ts');
		const cleanup = vi.fn();
		onSignOut(cleanup);
		await expect(signOut()).rejects.toThrow('403');
		expect(assign).not.toHaveBeenCalled();
		expect(cleanup).not.toHaveBeenCalled();
	});

	it('rejects without navigating on a network error', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => {
				throw new TypeError('Failed to fetch');
			})
		);
		const assign = vi.fn();
		vi.stubGlobal('location', { assign });
		const { signOut } = await import('./session.ts');
		await expect(signOut()).rejects.toThrow('Failed to fetch');
		expect(assign).not.toHaveBeenCalled();
	});
});

describe('signOut and the tab session', () => {
	it('forgets the last group and the sign-in loop guard', async () => {
		const store = new Map([
			['myfi.lastGroup', '4'],
			['myfi.loginRedirectAt', '1765500000000'],
			['other', 'kept']
		]);
		vi.stubGlobal('sessionStorage', {
			getItem: (k: string) => store.get(k) ?? null,
			setItem: (k: string, v: string) => store.set(k, v),
			removeItem: (k: string) => store.delete(k)
		});
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(null, { status: 204 }))
		);
		vi.stubGlobal('location', { assign: () => {} });
		const { signOut } = await import('./session.ts');
		await signOut();
		expect([...store.keys()]).toEqual(['other']);
	});
});
