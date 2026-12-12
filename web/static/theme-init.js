// Sets the theme before the first paint. It is a file of its own, because the
// Content Security Policy allows no inline scripts. The logic matches
// resolveTheme and loadThemeChoice in src/lib/theme.ts.
(function () {
	var choice = 'system';
	try {
		var stored = localStorage.getItem('myfi.theme');
		if (stored === 'dark' || stored === 'light') choice = stored;
	} catch {
		// Storage is blocked: follow the device.
	}
	var light =
		choice === 'light' ||
		(choice === 'system' && matchMedia('(prefers-color-scheme: light)').matches);
	document.documentElement.setAttribute('data-theme', light ? 'light' : 'dark');
})();
