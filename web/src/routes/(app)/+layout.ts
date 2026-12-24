import { redirect } from '@sveltejs/kit';
import { resolve } from '$app/paths';
import { api, call } from '#lib/api/client.ts';
import { loadMe } from '#lib/session.ts';

// Every person page sits inside the app shell, which lists the person's groups
// in the sidebar. Pages that need the groups read them from `data`:
//
//   groups       the person's groups, with their members' IDs (empty when there
//                are none, or on failure)
//   groupsError  null when the groups loaded, else the error. Then `groups` is
//                empty because the load failed, not because the person has no
//                group. Show "Groups could not be loaded." (with LoadFailed,
//                which offers sign-in after a 401) and not an empty-state text.
//
// A 401 has already sent the browser to sign in, unless it did so in the last
// 30 seconds. Other failures do not stop the page: it still renders, and shows
// the error.
export async function load() {
	// /me goes first, before any other API read of this page load. The service
	// worker checks whose answers it holds when /me arrives, and deletes them
	// if they belong to someone else; an answer saved in parallel before that
	// check would be deleted with them.
	const me = await loadMe().catch(() => null);
	// An administrator has no person pages: open the admin pages, as the
	// landing page does.
	if (me?.kind === 'admin') redirect(307, resolve('/admin'));
	let groups: { id: number; name: string; members: { id: number }[] }[] = [];
	let groupsError: unknown = null;
	try {
		const list = await call(api.GET('/groups'));
		groups = list.map((g) => ({
			id: g.id,
			name: g.name,
			members: g.members.map((m) => ({ id: m.id }))
		}));
	} catch (err) {
		groupsError = err ?? new Error('The groups could not be loaded');
	}
	return { groups, groupsError, name: me?.person?.name ?? null };
}
