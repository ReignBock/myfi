export type Tokens = {
	bg: string;
	sidebar: string;
	surface: string;
	surface2: string;
	border: string;
	text: string;
	muted: string;
	accent: string;
	onAccent: string;
	attention: string;
	/** The red "!" of an alert, and its mark. */
	needs: string;
	onNeeds: string;
	/** The yellow triangle of a warning, its outline, and its mark. */
	warning: string;
	warningEdge: string;
	onWarning: string;
	/** A loan payment's split. Series colors only: text never uses them. */
	splitPrincipal: string;
	splitInterest: string;
	splitEscrow: string;
	/** Tag colours: the text, on a bubble of 16% of it (see tint). */
	tagSynced: string;
	tagManual: string;
	tagShared: string;
	tagEstimate: string;
	tagBank: string;
	tagKind: string;
	tagCurrency: string;
	tagHidden: string;
};

// The palette of the page system design (2026-12-20, section 5.2). app.css holds the same values as CSS custom properties, and a
// test keeps the two in step.
export const themes: { dark: Tokens; light: Tokens } = {
	dark: {
		bg: '#0a0d14',
		sidebar: '#0d111a',
		surface: '#141a26',
		surface2: '#1b2231',
		border: '#263043',
		text: '#e8ecf3',
		muted: '#8b96ab',
		accent: '#5b9cf5',
		onAccent: '#0a0d14',
		attention: '#f0a33a',
		needs: '#f26b6b',
		onNeeds: '#0a0d14',
		warning: '#facc15',
		warningEdge: '#facc15',
		onWarning: '#0a0d14',
		splitPrincipal: '#338ced',
		splitInterest: '#e76624',
		splitEscrow: '#00a888',
		tagSynced: '#5b9cf5',
		tagManual: '#2fbf9f',
		tagShared: '#b49af5',
		tagEstimate: '#f0a33a',
		tagBank: '#f08aa8',
		tagKind: '#a6d05d',
		tagCurrency: '#f58b5c',
		tagHidden: '#4fc3d9'
	},
	light: {
		bg: '#e9edf2',
		sidebar: '#f4f6f9',
		surface: '#ffffff',
		surface2: '#f1f4f8',
		border: '#e1e6ed',
		text: '#111827',
		muted: '#5b6576',
		accent: '#1d63d8',
		onAccent: '#ffffff',
		attention: '#a74c08',
		needs: '#b92525',
		onNeeds: '#ffffff',
		warning: '#facc15',
		warningEdge: '#8a5a00',
		onWarning: '#2b1c00',
		splitPrincipal: '#257de0',
		splitInterest: '#f47230',
		splitEscrow: '#00b894',
		tagSynced: '#1a58c4',
		tagManual: '#086b58',
		tagShared: '#6b46c1',
		tagEstimate: '#9a4607',
		tagBank: '#b4235a',
		tagKind: '#4a6b0f',
		tagCurrency: '#a83c0c',
		tagHidden: '#0b6577'
	}
};

function channel(v: number): number {
	const s = v / 255;
	return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
}

function luminance(hex: string): number {
	const n = parseInt(hex.slice(1), 16);
	return (
		0.2126 * channel((n >> 16) & 255) + 0.7152 * channel((n >> 8) & 255) + 0.0722 * channel(n & 255)
	);
}

/** The WCAG contrast ratio of two `#rrggbb` colors, from 1 to 21. */
export function contrast(a: string, b: string): number {
	const la = luminance(a);
	const lb = luminance(b);
	return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** The colour share of fg laid over bg, as CSS color-mix(in srgb) gives it. */
export function tint(fg: string, bg: string, share: number): string {
	const a = parseInt(fg.slice(1), 16);
	const b = parseInt(bg.slice(1), 16);
	let out = '#';
	for (const shift of [16, 8, 0]) {
		const v = Math.round(((a >> shift) & 255) * share + ((b >> shift) & 255) * (1 - share));
		out += v.toString(16).padStart(2, '0');
	}
	return out;
}
