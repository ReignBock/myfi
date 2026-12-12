import { api, call } from '#lib/api/client.ts';

// Every person page sits inside the app shell, which lists the person's groups
// in the sidebar. A failed load leaves the list empty: the page itself shows
// the error, and a 401 has already sent the browser to sign in.
export async function load() {
	try {
		const groups = await call(api.GET('/groups'));
		return { groups: groups.map((g) => ({ id: g.id, name: g.name })) };
	} catch {
		return { groups: [] };
	}
}
