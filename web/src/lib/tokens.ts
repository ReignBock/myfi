export type Tokens = {
	bg: string;
	surface: string;
	surface2: string;
	border: string;
	text: string;
	muted: string;
	accent: string;
	onAccent: string;
	attention: string;
	/** A loan payment's split. Series colors only: text never uses them. */
	splitPrincipal: string;
	splitInterest: string;
	splitEscrow: string;
};

// The design's palette (section 7). The dark accent is adjusted for contrast
// (decision D9). app.css holds the same values as CSS custom properties, and a
// test keeps the two in step.
export const themes: { dark: Tokens; light: Tokens } = {
	dark: {
		bg: '#111827',
		surface: '#1f2937',
		surface2: '#374151',
		border: '#374151',
		text: '#f3f4f6',
		muted: '#9ca3af',
		accent: '#818cf8',
		onAccent: '#111827',
		attention: '#f59e0b',
		splitPrincipal: '#338ced',
		splitInterest: '#e76624',
		splitEscrow: '#00a888'
	},
	light: {
		bg: '#f9fafb',
		surface: '#ffffff',
		surface2: '#f3f4f6',
		border: '#e5e7eb',
		text: '#111827',
		muted: '#6b7280',
		accent: '#4f46e5',
		onAccent: '#ffffff',
		attention: '#b45309',
		splitPrincipal: '#257de0',
		splitInterest: '#f47230',
		splitEscrow: '#00b894'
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
