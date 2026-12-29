// route is the route ID for resolve() (it names the (app) layout group).
// path is the address the link opens.
export type NavItem = {
	route:
		| '/(app)/overview'
		| '/(app)/accounts'
		| '/(app)/finance-day'
		| '/(app)/bills'
		| '/(app)/splits'
		| '/(app)/add'
		| '/(app)/history'
		| '/(app)/income'
		| '/(app)/profile'
		| '/(app)/suggestions';
	path:
		| '/overview'
		| '/accounts'
		| '/finance-day'
		| '/bills'
		| '/splits'
		| '/add'
		| '/history'
		| '/income'
		| '/profile'
		| '/suggestions';
	label: string;
	/** The phone tab bar's icon. */
	icon?: IconName;
	/** Links shown indented under this one, in the sidebar only. */
	children?: NavItem[];
};

export type IconName = 'overview' | 'accounts' | 'add' | 'finance-day' | 'bills';

// The phone tab bar: four places and Add in the middle. Bills covers Splits, which the tabs at
// the top of both screens switch between. Profile, Income, History and Help open from the top
// bar's menu.
export const tabs: NavItem[] = [
	{ route: '/(app)/overview', path: '/overview', label: 'Overview', icon: 'overview' },
	{ route: '/(app)/accounts', path: '/accounts', label: 'Accounts', icon: 'accounts' },
	{ route: '/(app)/add', path: '/add', label: 'Add a bill', icon: 'add' },
	{ route: '/(app)/finance-day', path: '/finance-day', label: 'Finance day', icon: 'finance-day' },
	{ route: '/(app)/bills', path: '/bills', label: 'Bills', icon: 'bills' }
];

// The desktop sidebar's links. On desktop, the Add bill button on Bills
// opens the form. All Suggestions sits under Overview, with the number waiting
// beside it, and Splits under Bills.
// Accounts also covers each account's own screen, /accounts/<id>.
export const sidebarItems: NavItem[] = [
	{
		route: '/(app)/overview',
		path: '/overview',
		label: 'Overview',
		children: [{ route: '/(app)/suggestions', path: '/suggestions', label: 'All Suggestions' }]
	},
	{ route: '/(app)/accounts', path: '/accounts', label: 'Accounts' },
	{ route: '/(app)/income', path: '/income', label: 'Income' },
	{
		route: '/(app)/bills',
		path: '/bills',
		label: 'Bills',
		children: [{ route: '/(app)/splits', path: '/splits', label: 'Splits' }]
	},
	{ route: '/(app)/finance-day', path: '/finance-day', label: 'Finance day' },
	{ route: '/(app)/history', path: '/history', label: 'History' },
	{ route: '/(app)/profile', path: '/profile', label: 'Profile' }
];

/** Whether the link at href is the current page. */
export function isActive(path: string, href: string): boolean {
	return path === href || path.startsWith(href + '/');
}
