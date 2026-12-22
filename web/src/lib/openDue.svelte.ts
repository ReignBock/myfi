// The amount due a prompt's Review asked to open, by dueKey. The account
// screen sets it as it opens the Amounts due tab; that tab's table opens the
// row's menu and clears it.
export const dueToOpen = $state<{ key: string | null }>({ key: null });
