// Writes the in-app help pages from the user guide. Run it with `just gen`.
//
// It reads the Markdown the guide uses: headings, paragraphs of one line, the
// two kinds of list, links, inline code and *emphasis*. Anything else stops it
// with the file and the text, so a page never shows raw Markdown.

import { mkdir, readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { format, resolveConfig } from 'prettier';

const guide = path.join(import.meta.dirname, '../docs/user/src');
const help = path.join(import.meta.dirname, 'src/routes/(app)/help');

// The guide's pages that are also in the app. Each one's address is its file
// name. The help index (help/+page.svelte) is written by hand.
const sources = [
	'start/install.md',
	'start/dates.md',
	'start/ai.md',
	'bills/bills.md',
	'bills/splitting.md',
	'bills/settling.md',
	'accounts/bank.md',
	'accounts/manual.md',
	'accounts/promotions.md',
	'accounts/loans.md',
	'accounts/savings.md',
	'accounts/finance-days.md',
	'accounts/linking.md',
	'accounts/sharing.md',
	'budget/income.md',
	'budget/finance-day.md',
	'offline.md'
];

/** @param {string} source */
const slug = (source) => path.basename(source, '.md');

/** @type {Record<string, string>} */
const entities = {
	'&': '&amp;',
	'<': '&lt;',
	'>': '&gt;',
	'{': '&lbrace;',
	'}': '&rbrace;'
};

/** @param {string} text */
const escape = (text) => text.replace(/[&<>{}]/g, (c) => entities[c] ?? c);

/**
 * The address of a linked help page, or nothing for a heading on the same page.
 * @param {string} source @param {string} target
 */
function linked(source, target) {
	if (target.startsWith('#')) return undefined;
	const page = path.posix.join(path.posix.dirname(source), target);
	if (!sources.includes(page)) throw new Error(`${source}: ${target} is not a help page`);
	return `/(app)/help/${slug(page)}`;
}

/** @param {string} source @param {string} text @returns {string} */
function inline(source, text) {
	let html = '';
	let end = 0;
	/** @param {string} plain */
	const add = (plain) => {
		if (/[*`[\]\\<>]/.test(plain)) throw new Error(`${source}: cannot read "${plain}"`);
		html += escape(plain);
	};
	for (const m of text.matchAll(/`([^`]+)`|\*([^*]+)\*|\[([^\]]+)\]\(([^)]+)\)/g)) {
		add(text.slice(end, m.index));
		end = m.index + m[0].length;
		const [, code, emphasis, label, target] = m;
		if (code) html += `<code>${escape(code)}</code>`;
		else if (emphasis) html += `<em>${escape(emphasis)}</em>`;
		else if (label && target) {
			const href = linked(source, target);
			html += href ? `<a href={resolve('${href}')}>${escape(label)}</a>` : escape(label);
		}
	}
	add(text.slice(end));
	return html;
}

/** @param {string} source @param {string} block */
function blockHtml(source, block) {
	const lines = block.split('\n');
	for (const [tag, marker] of /** @type {const} */ ([
		['ul', /^- /],
		['ol', /^\d+\. /]
	])) {
		if (!lines.every((l) => marker.test(l))) continue;
		const items = lines.map((l) => `<li>${inline(source, l.replace(marker, ''))}</li>`);
		return `<${tag}>${items.join('\n')}</${tag}>`;
	}
	if (lines.length > 1 || /^(#(?!# )|[>|+\s]|- |\d+[.)] |---)/.test(block)) {
		throw new Error(`${source}: cannot read "${block}"`);
	}
	if (block.startsWith('## ')) return `\n<h2>${inline(source, block.slice(3))}</h2>`;
	return `<p>${inline(source, block)}</p>`;
}

/** @param {string} source */
async function write(source) {
	const markdown = await readFile(path.join(guide, source), 'utf8');
	const [heading = '', ...blocks] = markdown.trim().split(/\n{2,}/);
	if (!/^# .+$/.test(heading)) throw new Error(`${source}: the first line is not its title`);
	const body = blocks.map((b) => blockHtml(source, b)).join('\n');
	const page = `<!-- Written by web/help.mjs from docs/user/src/${source}. Edit that file, then run just gen. -->
<script lang="ts">
	${body.includes('{resolve(') ? "import { resolve } from '$app/paths';" : ''}
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="${escape(heading.slice(2)).replaceAll('"', '&quot;')}">${body}</HelpTopic>
`;
	const file = path.join(help, slug(source), '+page.svelte');
	await mkdir(path.dirname(file), { recursive: true });
	await writeFile(file, await format(page, { ...(await resolveConfig(file)), filepath: file }));
}

await Promise.all(sources.map(write));
