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
	<p>Bank connection shows Connected. myFi uses the token once and does not keep it.</p>

	<h2>The first sync</h2>
	<ol>
		<li>Tap Sync now under Bank connection.</li>
		<li>Open Overview. Your accounts are in the Accounts list.</li>
	</ol>
	<p>
		myFi reads older history a little each day. Until it is done, Profile shows Older history is
		still being read.
	</p>

	<h2>Check each account's kind</h2>
	<p>myFi guesses the kind of each synced account, such as checking or credit card.</p>
	<p>Each new account shows under Needs attention on Overview until you check its kind.</p>
	<ol>
		<li>Open the account from Overview.</li>
		<li>Under Account kind, tap Confirm kind if the guess is right.</li>
		<li>If it is wrong, choose the kind in Kind and tap Change kind.</li>
	</ol>

	<h2>Daily sync and Sync now</h2>
	<p>myFi syncs each connection once a day.</p>
	<p>
		To sync sooner, tap Sync now on Overview or in Profile. You can use it once every 15 minutes and
		10 times a day.
	</p>
	<p>While it waits, myFi shows when you can use Sync now again.</p>

	<h2>Needs attention</h2>
	<p>Bank errors show under Needs attention on Overview, with the message from SimpleFIN Bridge.</p>
	<p>When a bank asks you to sign in again, do that in SimpleFIN Bridge. The next sync reads it.</p>

	<h2>Disconnect</h2>
	<ol>
		<li>Open Profile.</li>
		<li>Under Bank connection, tap Disconnect.</li>
		<li>Tap Disconnect again to confirm.</li>
	</ol>
	<p>Your synced accounts and their history stay. They stop syncing.</p>
	<p>To connect again, paste a new setup token and tap Connect.</p>

	<h2>Synced data stays as the bank sent it</h2>
	<p>No one can change a synced balance, or a synced transaction's date, amount, or description.</p>
	<p>You can add comments and links to a synced transaction.</p>
</HelpTopic>
