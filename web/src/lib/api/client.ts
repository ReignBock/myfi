import createClient from 'openapi-fetch';
import type { paths } from './schema';
import { noteAnswer } from '../offline.ts';

/** The typed client for the myFi API. Every page uses it. */
export const api = createClient<paths>({ baseUrl: '/api/v1', credentials: 'same-origin' });

// Every answer passes here once, so the offline banner knows when the pages
// show answers saved on the device.
api.use({
	onResponse({ response }) {
		noteAnswer(response);
	}
});

/**
 * A client for reads in the background that are not what the page shows,
 * such as the sidebar's count of suggestions waiting. Its answers never set
 * or clear the offline banner.
 */
export const backgroundApi = createClient<paths>({
	baseUrl: '/api/v1',
	credentials: 'same-origin'
});

/** What the API says went wrong, from its RFC 9457 problem body. */
interface Problem {
	title: string;
	detail?: string;
	/** For a 422, the request field that is not valid. */
	field?: string;
}

/** A non-2xx answer from the API. */
export class ApiError extends Error {
	status: number;
	problem: Problem;

	constructor(status: number, problem: Problem) {
		super(problem.detail ? `${problem.title}: ${problem.detail}` : problem.title);
		this.name = 'ApiError';
		this.status = status;
		this.problem = problem;
	}
}

function toProblem(error: unknown, response: Response): Problem {
	const fallback = response.statusText || `HTTP ${response.status}`;
	if (typeof error !== 'object' || error === null) {
		return { title: fallback };
	}
	const e = error as Record<string, unknown>;
	const problem: Problem = { title: typeof e.title === 'string' && e.title ? e.title : fallback };
	if (typeof e.detail === 'string') problem.detail = e.detail;
	if (typeof e.field === 'string') problem.field = e.field;
	return problem;
}

/** What a failed write says to the person: the API's detail, else fallback. */
export function problemText(err: unknown, fallback: string): string {
	return err instanceof ApiError && err.problem.detail ? err.problem.detail : fallback;
}

/**
 * What a screen says of a save that failed after its form went away. fallback says
 * what failed and to try again. A reason from the server takes the place of the
 * second part.
 */
export function lateProblem(err: unknown, fallback: string): string {
	const reason = problemText(err, '');
	return reason ? fallback.replace('Try again.', reason) : fallback;
}

/** The sign-in URL that comes back to the current page afterwards. */
export function loginURL(): string {
	return `/auth/login?return=${encodeURIComponent(location.pathname + location.search)}`;
}

const redirectKey = 'myfi.loginRedirectAt';
const redirectPause = 30_000;

/**
 * Reports whether sign-in may start now, and records the time when it may.
 * A 401 right after signing in again would otherwise loop between the page
 * and the provider. Without session storage, sign-in always may start.
 */
function mayRedirectToLogin(): boolean {
	const now = Date.now();
	try {
		const last = Number(sessionStorage.getItem(redirectKey));
		if (last && now - last < redirectPause) return false;
		sessionStorage.setItem(redirectKey, String(now));
	} catch {
		// Storage is blocked or missing: redirect without the guard.
	}
	return true;
}

/** Whether err is the API saying the session has ended (a 401). */
export function isSignedOut(err: unknown): boolean {
	return err instanceof ApiError && err.status === 401;
}

/** Whether err is the API saying that what was asked for is not there for this person. */
export function isGone(err: unknown): boolean {
	return err instanceof ApiError && (err.status === 403 || err.status === 404);
}

/**
 * Sends the browser to sign in, back to the current page after, unless it
 * already did so in the last 30 seconds. Reports whether it did. Every
 * automatic sign-in redirect goes through here.
 */
function redirectToLogin(): boolean {
	if (!mayRedirectToLogin()) return false;
	location.assign(loginURL());
	return true;
}

/**
 * Waits for an API call and returns its data. A non-2xx answer throws an
 * ApiError. A 401 also sends the browser to sign in, and comes back here after,
 * unless it already did so in the last 30 seconds.
 */
export async function call<T>(
	p: Promise<{ data?: T; error?: unknown; response: Response }>
): Promise<T> {
	const { data, error, response } = await p;
	if (response.ok) {
		return data as T;
	}
	if (response.status === 401) redirectToLogin();
	throw new ApiError(response.status, toProblem(error, response));
}
