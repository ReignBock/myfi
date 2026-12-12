export type ThemeChoice = 'system' | 'dark' | 'light';

const key = 'myfi.theme';

/** The theme to show. The system choice is light only when the device prefers light. */
export function resolveTheme(choice: ThemeChoice, prefersLight: boolean): 'dark' | 'light' {
	if (choice === 'system') return prefersLight ? 'light' : 'dark';
	return choice;
}

/** The choice stored on this device, or 'system' when none is stored. */
export function loadThemeChoice(): ThemeChoice {
	try {
		const v = localStorage.getItem(key);
		return v === 'dark' || v === 'light' || v === 'system' ? v : 'system';
	} catch {
		return 'system';
	}
}

export function saveThemeChoice(c: ThemeChoice): void {
	try {
		localStorage.setItem(key, c);
	} catch {
		// Storage can be blocked. The choice then lasts until the page closes.
	}
}

/** Sets data-theme on <html>. app.css defines both themes under that attribute. */
export function applyTheme(choice: ThemeChoice): void {
	const prefersLight = window.matchMedia('(prefers-color-scheme: light)').matches;
	document.documentElement.dataset.theme = resolveTheme(choice, prefersLight);
}
