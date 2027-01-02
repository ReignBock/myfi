<!-- Written by web/help.mjs from docs/user/src/accounts/sharing.md. Edit that file, then run just gen. -->
<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Share an account">
	<p>Every account is private to you until you share it.</p>

	<h2>Share an account</h2>
	<ol>
		<li>
			Open the account, tap the menu button at the top right, then Account Settings. Find Sharing.
		</li>
		<li>Choose the Person.</li>
		<li>Choose View or Edit in Rights.</li>
		<li>Tap Share.</li>
	</ol>
	<p>Only the account's owner sees Sharing.</p>

	<h2>What each right allows</h2>
	<p>
		View lets a person see the account, its transactions, its details, and the bills paid from it,
		and add comments.
	</p>
	<p>Edit also lets them:</p>
	<ul>
		<li>Rename the account and save its login page.</li>
		<li>Edit card, loan, and promotion details, and plan payments.</li>
		<li>Set the Savings deposit of a savings account.</li>
		<li>Add and change expected transactions, and bills paid from the account.</li>
		<li>Link transactions and accept suggestions.</li>
		<li>On a manual account, add transactions and confirm or adjust predictions.</li>
	</ul>
	<p>
		Only the owner can share, hide, or remove the account. The bank connection belongs to one
		person.
	</p>

	<h2>Change or stop sharing</h2>
	<ul>
		<li>To change rights, choose View or Edit next to the person.</li>
		<li>To stop, tap Stop sharing next to the person.</li>
	</ul>

	<h2>Joint bank accounts</h2>
	<p>One person connects the joint account and shares it with the others.</p>

	<h2>Personal and Shared</h2>
	<p>Once an account is shared with you, Overview and Accounts have two views.</p>
	<ul>
		<li>Personal: only your own accounts.</li>
		<li>Shared: your accounts and every account shared with you.</li>
	</ul>

	<h2>Comments</h2>
	<ol>
		<li>Tap a transaction to open it. Its comments show under it.</li>
		<li>Type in Comment and tap Add comment.</li>
	</ol>
	<p>Everyone who can see the account reads the comments.</p>

	<h2>A split shares one transaction only</h2>
	<p>
		A transaction that a group splits, or that pays a split bill, is visible to everyone in the
		group, even from a private account. They see its date, amount, description, and account name.
		Nothing else from the account is shared.
	</p>

	<h2>Hide or remove an account</h2>
	<p>Open the account, tap the menu button at the top right, then Account Settings.</p>
	<ul>
		<li>
			Hide account keeps it, but only you see it and it counts in no total. It shows with a Hidden
			tag on Overview and under Hidden on Accounts. Tap Show account to undo it.
		</li>
		<li>
			Remove account deletes it and its transactions. Transactions linked to split bills stay on
			their bills.
		</li>
	</ul>
</HelpTopic>
