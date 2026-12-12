// route is the route ID for resolve() (it names the (app) layout group).
// path is the address the link opens.
export type NavItem = {
	route: '/(app)/splits' | '/(app)/add' | '/(app)/history' | '/(app)/profile';
	path: '/splits' | '/add' | '/history' | '/profile';
	label: string;
};

// The phone tab bar.
export const tabs: NavItem[] = [
	{ route: '/(app)/splits', path: '/splits', label: 'Splits' },
	{ route: '/(app)/add', path: '/add', label: 'Add' },
	{ route: '/(app)/history', path: '/history', label: 'History' },
	{ route: '/(app)/profile', path: '/profile', label: 'Profile' }
];

// The desktop sidebar's fixed links. Adding a bill sits inside each group there.
export const sidebarItems: NavItem[] = [
	{ route: '/(app)/splits', path: '/splits', label: 'Splits' },
	{ route: '/(app)/history', path: '/history', label: 'History' },
	{ route: '/(app)/profile', path: '/profile', label: 'Profile' }
];

/** Whether the link at href is the current page. */
export function isActive(path: string, href: string): boolean {
	return path === href || path.startsWith(href + '/');
}
