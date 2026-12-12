import { api, call } from '#lib/api/client.ts';

// Every person page sits inside the app shell, which lists the person's groups
// in the sidebar. Pages that need the groups read them from `data`:
//
//   groups       the person's groups (empty when there are none, or on failure)
//   groupsError  true when the groups could not be loaded. Then `groups` is empty
//                because the load failed, not because the person has no group.
//                Show "Groups could not be loaded." and not an empty-state text.
//
// A 401 has already sent the browser to sign in. Other failures do not stop the
// page: it still renders, and shows this flag.
export async function load() {
	try {
		const groups = await call(api.GET('/groups'));
		return { groups: groups.map((g) => ({ id: g.id, name: g.name })), groupsError: false };
	} catch {
		return { groups: [], groupsError: true };
	}
}
