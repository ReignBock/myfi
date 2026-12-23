<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Connect an AI app">
	<p>
		An AI app, such as Claude Code, can read your myFi data and, if you allow it, add and change
		things. It sees exactly what you see, and nothing else.
	</p>

	<h2>Turn on AI access</h2>
	<ol>
		<li>Open Profile and find AI access.</li>
		<li>Turn on Allow AI access.</li>
		<li>To let the AI app make changes, turn on Allow changes.</li>
	</ol>
	<p>Both switches are off until you turn them on. Each person has their own.</p>
	<p>
		With Allow changes off, the AI app can only read. A switch takes effect on the next request the
		AI app makes.
	</p>

	<h2>Connect the app</h2>
	<ol>
		<li>Ask whoever runs myFi for the client ID.</li>
		<li>
			On your computer, run this command. Replace the client ID and the address with yours:
			<code>
				claude mcp add --transport http --client-id &lt;client ID&gt; --callback-port 8765 myfi
				https://myfi.example.com/mcp
			</code>
		</li>
		<li>In Claude Code, run <code>/mcp</code>, choose myfi, and choose Authenticate.</li>
		<li>The app opens your browser. Sign in with your family's sign-in service.</li>
		<li>Approve the access.</li>
	</ol>
	<p>To connect again, or to approve a different set of rights, run the same steps.</p>

	<h2>What the AI app can do</h2>
	<ul>
		<li>
			Read bills, groups, accounts, transactions, amounts due, and the finance day with its
			look-ahead.
		</li>
		<li>
			With Allow changes on, add and change bills and accounts, link transactions, settle months,
			and set Spending Budgets, pay, and expected transactions.
		</li>
		<li>Add a loan or card in one step from a document you give it.</li>
	</ul>
	<p>
		An AI app cannot connect or disconnect a bank, and it cannot change these switches. Do those in
		myFi.
	</p>

	<h2>See what the AI app changed</h2>
	<p>
		Profile lists your own changes under Changes. These are your finance days, your AI access
		switches, and changes to your Personal budget panel.
	</p>
	<p>
		Group History and an account's History list the rest: groups, members, bill types, bills,
		recurring bills, auto-confirm, comments, and rejected suggestions.
	</p>
	<p>
		A change made through an AI app shows your name with (AI) after it, for example Jordan (AI).
	</p>
</HelpTopic>
