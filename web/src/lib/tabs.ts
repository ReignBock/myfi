// A screen's tabs live in the address as ?tab=<id>, so Back, a reload and a
// shared link keep the open tab. The first tab is the default and has no
// ?tab=.

/** The parts of a page address the tabs read: a URL, or SvelteKit's page.url. */
type Address = {
	pathname: string;
	searchParams: { get(name: string): string | null; toString(): string };
};

/** The open tab: the address's tab when the screen has it, else the first. */
export function currentTab(url: Address, ids: string[]): string {
	const tab = url.searchParams.get('tab');
	return tab !== null && ids.includes(tab) ? tab : (ids[0] ?? '');
}

/** The address that opens tab id, keeping the address's other parameters. */
export function tabHref(url: Address, id: string, ids: string[]): string {
	const params = new URLSearchParams(url.searchParams.toString());
	if (id === ids[0]) params.delete('tab');
	else params.set('tab', id);
	const query = params.toString();
	return query ? `${url.pathname}?${query}` : url.pathname;
}
