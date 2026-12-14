import { parseView } from '#lib/overview.ts';
import type { PageLoad } from './$types';

// The view is in the address (?view=mine), so Back returns to the other one.
export const load: PageLoad = ({ url }) => ({ view: parseView(url.searchParams.get('view')) });
