import { rateFormFromQuery } from '#lib/savings.ts';
import type { PageLoad } from './$types';

// The account is in the address, and ?since= lists its transactions from a
// day on, as an amount due opens it. Back returns to the full list. On a
// savings account, ?rate=&from= opens Change rate on that date with the
// estimate as a hint, as Update the rate on the Overview does.
export const load: PageLoad = ({ params, url }) => {
	const since = url.searchParams.get('since');
	return {
		id: Number(params.id),
		since: since && /^\d{4}-\d{2}-\d{2}$/.test(since) ? since : null,
		rateForm: rateFormFromQuery(url.searchParams)
	};
};
