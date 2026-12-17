import { writable, type Readable } from 'svelte/store';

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

const choice = writable<ThemeChoice>(loadThemeChoice());

/**
 * The choice on this device, shared by every control that shows it: the
 * Profile radios and the sidebar button. Another tab's save updates it too.
 */
export const themeChoice: Readable<ThemeChoice> = { subscribe: choice.subscribe };

/** Saves a choice on this device, shows it, and tells every control. */
export function setThemeChoice(c: ThemeChoice): void {
	saveThemeChoice(c);
	choice.set(c);
	applyTheme(c);
}

const order: ThemeChoice[] = ['system', 'light', 'dark'];

/** The sidebar button's next choice: Auto, then Light, then Dark, then Auto. */
export function nextTheme(c: ThemeChoice): ThemeChoice {
	return order[(order.indexOf(c) + 1) % order.length]!;
}

const names: Record<ThemeChoice, string> = { system: 'Auto', light: 'Light', dark: 'Dark' };

/** What a choice is called on Profile and on the sidebar button. */
export function themeName(c: ThemeChoice): string {
	return names[c];
}

/** The sidebar button's label: "Theme: Auto. Switch to Light." */
export function themeButtonLabel(c: ThemeChoice): string {
	return `Theme: ${names[c]}. Switch to ${names[nextTheme(c)]}.`;
}

/** Sets data-theme on <html>. app.css defines both themes under that attribute. */
export function applyTheme(choice: ThemeChoice): void {
	const prefersLight = window.matchMedia('(prefers-color-scheme: light)').matches;
	document.documentElement.dataset.theme = resolveTheme(choice, prefersLight);
}

/**
 * Keeps the theme in step while the page is open: when the device's setting
 * changes, and when another tab saves a choice. Returns a function that stops it.
 */
export function watchTheme(): () => void {
	const query = window.matchMedia('(prefers-color-scheme: light)');
	const update = () => {
		const c = loadThemeChoice();
		choice.set(c);
		applyTheme(c);
	};
	const onStorage = (e: StorageEvent) => {
		if (e.key === key || e.key === null) update();
	};
	query.addEventListener('change', update);
	window.addEventListener('storage', onStorage);
	return () => {
		query.removeEventListener('change', update);
		window.removeEventListener('storage', onStorage);
	};
}
