import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, call, isGone, isSignedOut, lateProblem, problemText } from './client';

function answer<T>(status: number, body: { data?: T; error?: unknown }, statusText = '') {
	return Promise.resolve({ ...body, response: new Response(null, { status, statusText }) });
}

describe('call', () => {
	const assign = vi.fn();

	beforeEach(() => {
		vi.stubGlobal('location', { pathname: '/splits', search: '?group=2&month=2026-11', assign });
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		assign.mockReset();
	});

	it('returns the data of a 2xx answer', async () => {
		await expect(call(answer(200, { data: { id: 1 } }))).resolves.toEqual({ id: 1 });
		expect(assign).not.toHaveBeenCalled();
	});

	it('throws ApiError with the problem title and detail', async () => {
		const err = await call(
			answer(409, {
				error: { type: 'about:blank', title: 'Conflict', status: 409, detail: 'Month is settled.' }
			})
		).catch((e: unknown) => e);
		expect(err).toBeInstanceOf(ApiError);
		expect(err).toMatchObject({
			status: 409,
			problem: { title: 'Conflict', detail: 'Month is settled.' }
		});
		expect(assign).not.toHaveBeenCalled();
	});

	it('keeps the field of a 422', async () => {
		const err = await call(
			answer(422, { error: { title: 'Unprocessable Entity', detail: 'Too long.', field: 'name' } })
		).catch((e: unknown) => e);
		expect(err).toMatchObject({ status: 422, problem: { field: 'name' } });
	});

	it('falls back to the status text when the body is not a problem', async () => {
		const err = await call(answer(502, { error: 'Bad Gateway page' }, 'Bad Gateway')).catch(
			(e: unknown) => e
		);
		expect(err).toMatchObject({ status: 502, problem: { title: 'Bad Gateway' } });
	});

	it('names the status when there is no status text either', async () => {
		const err = await call(answer(500, { error: {} })).catch((e: unknown) => e);
		expect(err).toMatchObject({ status: 500, problem: { title: 'HTTP 500' } });
	});

	it('sends a 401 to sign in with the current path, and still throws', async () => {
		const err = await call(answer(401, { error: { title: 'Unauthorized' } })).catch(
			(e: unknown) => e
		);
		expect(err).toBeInstanceOf(ApiError);
		expect(assign).toHaveBeenCalledWith(
			'/auth/login?return=%2Fsplits%3Fgroup%3D2%26month%3D2026-11'
		);
	});
});

describe('call 401 loop guard', () => {
	const assign = vi.fn();
	let store: Map<string, string>;

	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date('2026-12-11T12:00:00Z'));
		store = new Map();
		vi.stubGlobal('location', { pathname: '/splits', search: '', assign });
		vi.stubGlobal('sessionStorage', {
			getItem: (k: string) => store.get(k) ?? null,
			setItem: (k: string, v: string) => void store.set(k, v),
			removeItem: (k: string) => void store.delete(k)
		});
	});

	afterEach(() => {
		vi.useRealTimers();
		vi.unstubAllGlobals();
		assign.mockReset();
	});

	const unauthorized = () => call(answer(401, { error: { title: 'Unauthorized' } }));

	it('does not send the browser to sign in again within 30 seconds', async () => {
		await expect(unauthorized()).rejects.toBeInstanceOf(ApiError);
		expect(assign).toHaveBeenCalledTimes(1);
		vi.advanceTimersByTime(29_000);
		const err = await unauthorized().catch((e: unknown) => e);
		expect(err).toMatchObject({ status: 401 });
		expect(assign).toHaveBeenCalledTimes(1);
	});

	it('sends the browser to sign in again after 30 seconds', async () => {
		await expect(unauthorized()).rejects.toBeInstanceOf(ApiError);
		vi.advanceTimersByTime(30_001);
		await expect(unauthorized()).rejects.toBeInstanceOf(ApiError);
		expect(assign).toHaveBeenCalledTimes(2);
	});

	it('still sends the browser to sign in when session storage fails', async () => {
		vi.stubGlobal('sessionStorage', {
			getItem: () => {
				throw new Error('denied');
			},
			setItem: () => {
				throw new Error('denied');
			}
		});
		await expect(unauthorized()).rejects.toBeInstanceOf(ApiError);
		expect(assign).toHaveBeenCalledTimes(1);
	});
});

describe('isSignedOut', () => {
	it('is true only for a 401 from the API', () => {
		expect(isSignedOut(new ApiError(401, { title: 'Unauthorized' }))).toBe(true);
		expect(isSignedOut(new ApiError(403, { title: 'Forbidden' }))).toBe(false);
		expect(isSignedOut(new TypeError('Failed to fetch'))).toBe(false);
		expect(isSignedOut(null)).toBe(false);
	});
});

describe('lateProblem', () => {
	const fallback = 'The bill could not be saved. Try again.';
	it('keeps what failed, and gives the reason when there is one', () => {
		const err = new ApiError(409, { title: 'Conflict', detail: 'The bill changed.' });
		expect(lateProblem(err, fallback)).toBe('The bill could not be saved. The bill changed.');
		expect(lateProblem(new TypeError('Failed to fetch'), fallback)).toBe(fallback);
	});
});

describe('problemText', () => {
	it('shows the API detail', () => {
		const err = new ApiError(409, {
			title: 'Conflict',
			detail: 'Sync now ran less than 15 minutes ago.'
		});
		expect(problemText(err, 'Try again.')).toBe('Sync now ran less than 15 minutes ago.');
	});
	it('falls back without a detail or for other errors', () => {
		expect(problemText(new ApiError(500, { title: 'Internal Server Error' }), 'Try again.')).toBe(
			'Try again.'
		);
		expect(problemText(new TypeError('Failed to fetch'), 'Try again.')).toBe('Try again.');
	});
});

describe('isGone', () => {
	it('is true for what is not there or not for this person', () => {
		for (const status of [403, 404])
			expect(isGone(new ApiError(status, { title: 'x' }))).toBe(true);
		expect(isGone(new ApiError(500, { title: 'x' }))).toBe(false);
		expect(isGone(new Error('x'))).toBe(false);
	});
});
