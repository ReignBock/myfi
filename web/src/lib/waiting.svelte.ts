// How much waits for the person, for the number beside Overview: the
// transactions with a suggested link, plus every alert and warning. The shell
// reads both lists on page changes, except on Overview and Suggestions: those
// pages read them anyway and set them, so the number follows an answer at
// once.

import { backgroundApi, call } from './api/client.ts';
import { byLevel } from './attention.ts';
import { transactionCount } from './suggestions.ts';

let links = $state(0);
let items = $state(0);
let alerts = $state(0);
// Each read or set of a list takes its next number; an answer is kept only if
// nothing newer came first.
let linkSeq = 0;
let itemSeq = 0;

/** The number waiting, 0 until read or when the read failed. */
export function waitingCount(): number {
	return links + items;
}

/** How many of them are alerts. */
export function alertCount(): number {
	return alerts;
}

/** The words after a link's name: "3 waiting", or "3 waiting, 1 alert". */
export function waitingLabel(count: number, alertsIn: number): string {
	const base = `${count} waiting`;
	if (alertsIn === 0) return base;
	return `${base}, ${alertsIn === 1 ? '1 alert' : `${alertsIn} alerts`}`;
}

function keepAttention(list: { level: string }[]) {
	items = list.length;
	alerts = byLevel(list).alerts.length;
}

/** Sets the links waiting from a list of suggestions just read. */
export function setWaiting(list: { transactionId: number }[]): void {
	linkSeq++;
	links = transactionCount(list);
}

/** Sets the alerts and warnings from an attention list just read. */
export function setAttention(list: { level: string }[]): void {
	itemSeq++;
	keepAttention(list);
}

/**
 * Reads the alerts and warnings again, in the background: the answer never
 * touches the offline banner. A failure keeps the last number.
 */
export async function refreshAttention(): Promise<void> {
	const mine = ++itemSeq;
	try {
		const list = await call(backgroundApi.GET('/attention'));
		if (mine === itemSeq) keepAttention(list.items);
	} catch {
		// The Suggestions screen shows its own errors.
	}
}

async function refreshLinks(): Promise<void> {
	const mine = ++linkSeq;
	try {
		const list = await call(backgroundApi.GET('/suggestions'));
		if (mine === linkSeq) links = transactionCount(list);
	} catch {
		// The Suggestions screen shows its own errors.
	}
}

/** Reads both lists again, in the background. */
export async function refreshWaiting(): Promise<void> {
	await Promise.all([refreshLinks(), refreshAttention()]);
}

/**
 * Whether the shell reads the count itself on a page change: the sidebar
 * (desktop) and the Overview tab (phones) both show it. Not on the pages that
 * read the lists anyway.
 */
export function readsWaiting(path: string): boolean {
	return path !== '/overview' && path !== '/suggestions';
}
