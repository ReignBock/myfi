import type { PageLoad } from './$types';

// The account is in the address, and ?since= lists its transactions from a
// day on, as an amount due opens it. Back returns to the full list.
export const load: PageLoad = ({ params, url }) => {
	const since = url.searchParams.get('since');
	return {
		id: Number(params.id),
		since: since && /^\d{4}-\d{2}-\d{2}$/.test(since) ? since : null
	};
};
