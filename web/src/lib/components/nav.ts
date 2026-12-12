export type NavItem = { href: '/' | '/add' | '/history' | '/profile'; label: string };

// The phone tab bar. Splits is the home page.
export const tabs: NavItem[] = [
	{ href: '/', label: 'Splits' },
	{ href: '/add', label: 'Add' },
	{ href: '/history', label: 'History' },
	{ href: '/profile', label: 'Profile' }
];

// The desktop sidebar's fixed links. Adding a bill sits inside each group there.
export const sidebarItems: NavItem[] = [
	{ href: '/', label: 'Splits' },
	{ href: '/history', label: 'History' },
	{ href: '/profile', label: 'Profile' }
];

/** Whether the link at href is the current page. Home matches only itself. */
export function isActive(path: string, href: string): boolean {
	if (href === '/') return path === '/';
	return path === href || path.startsWith(href + '/');
}
