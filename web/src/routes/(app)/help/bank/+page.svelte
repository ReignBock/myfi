<!-- Written by web/help.mjs from docs/user/src/accounts/bank.md. Edit that file, then run just gen. -->
<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Connect your bank">
	<p>
		myFi reads balances and transactions from your banks through SimpleFIN Bridge. Each person
		connects their own SimpleFIN Bridge account.
	</p>

	<h2>Connect</h2>
	<ol>
		<li>In SimpleFIN Bridge, connect your banks.</li>
		<li>In SimpleFIN Bridge, create a setup token and copy it.</li>
		<li>In myFi, open Profile.</li>
		<li>Under Bank connection, paste the token into Setup token.</li>
		<li>Tap Connect.</li>
	</ol>
	<p>Bank connection shows Connected.</p>

	<h2>The first sync</h2>
	<p>myFi syncs right after you tap Connect. Bank connection shows what the sync read.</p>
	<ol>
		<li>Wait until Bank connection shows Synced.</li>
		<li>Open Overview. Your accounts are in the Accounts list.</li>
	</ol>
	<p>
		myFi reads older history a little each day. Until it is done, Profile shows Older history is
		still being read.
	</p>
	<p>
		A bank sends only so much history. When the transactions do not make the whole balance, the
		account's Transactions list ends with Balance before these: the balance before its earliest
		transaction. The amounts then add up to the balance.
	</p>

	<h2>Check each account's kind</h2>
	<p>myFi guesses the kind of each synced account, such as checking or credit card.</p>
	<p>Each new account shows as a warning in Suggestions until you check its kind.</p>
	<ol>
		<li>Open the account from Overview.</li>
		<li>Next to Check this account's kind, tap Check. Tap Confirm kind if the guess is right.</li>
		<li>If it is wrong, choose the kind in Kind and tap Change kind.</li>
	</ol>

	<h2>Daily sync and Sync now</h2>
	<p>myFi syncs each connection once a day.</p>
	<p>
		To sync sooner, tap Sync now at the top of Accounts, or in Profile. You can use it once every 15
		minutes and 10 times in 24 hours.
	</p>
	<p>
		On Accounts, the number on the button is how many syncs are left, and while you wait the button
		says when it can run next. The dot beside it is green when the last sync was within a day, and
		amber when it is older or the bank is disconnected. Point at the time to see the exact date and
		time.
	</p>

	<h2>Open your bank's site</h2>
	<p>
		Next to the bank's name, an account shows Bank website when SimpleFIN Bridge sends the address.
		To go straight to the login page, save it:
	</p>
	<ol>
		<li>Open the account, tap the menu button at the top right, then Account Settings.</li>
		<li>Paste the address into Login page and tap Save login page.</li>
	</ol>
	<p>
		The link then says Log in. A manual account can have one too. To remove it, clear Login page and
		save.
	</p>

	<h2>Bank errors</h2>
	<p>Bank errors show as alerts on Overview, with the message from SimpleFIN Bridge.</p>
	<p>When a bank asks you to sign in again, do that in SimpleFIN Bridge. The next sync reads it.</p>

	<h2>Disconnect</h2>
	<ol>
		<li>Open Profile.</li>
		<li>Under Bank connection, tap Disconnect.</li>
		<li>Tap Disconnect again to confirm.</li>
	</ol>
	<p>Your synced accounts and their history stay. They stop syncing.</p>
	<p>To connect again, paste a new setup token and tap Connect.</p>
</HelpTopic>
