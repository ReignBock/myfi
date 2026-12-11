import createClient from 'openapi-fetch';
import type { paths } from './schema';

/** The typed client for the myFi API. Every page uses it. */
export const api = createClient<paths>({ baseUrl: '/api/v1', credentials: 'same-origin' });

/** What the API says went wrong, from its RFC 9457 problem body. */
export interface Problem {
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

/** The sign-in URL that comes back to the current page afterwards. */
export function loginURL(): string {
	return `/auth/login?return=${encodeURIComponent(location.pathname + location.search)}`;
}

/**
 * Waits for an API call and returns its data. A non-2xx answer throws an
 * ApiError. A 401 also sends the browser to sign in, and comes back here after.
 */
export async function call<T>(
	p: Promise<{ data?: T; error?: unknown; response: Response }>
): Promise<T> {
	const { data, error, response } = await p;
	if (response.ok) {
		return data as T;
	}
	if (response.status === 401) {
		location.assign(loginURL());
	}
	throw new ApiError(response.status, toProblem(error, response));
}
