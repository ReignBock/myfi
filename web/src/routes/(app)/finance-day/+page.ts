import type { PageLoad } from './$types';

// ?on= picks a past finance day or the upcoming one: the latest one on or
// before that date.
// Without it the page shows the current finance day.
export const load: PageLoad = ({ url }) => {
	const on = url.searchParams.get('on');
	return { on: on && /^\d{4}-\d{2}-\d{2}$/.test(on) ? on : null };
};
