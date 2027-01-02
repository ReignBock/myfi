<!-- Written by web/help.mjs from docs/user/src/offline.md. Edit that file, then run just gen. -->
<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Using myFi without a connection">
	<h2>What works</h2>
	<p>The installed app shows the last data it loaded when you have no connection.</p>
	<p>An update clears that data. Open myFi again with a connection to load it.</p>
	<p>
		myFi marks that data as possibly out of date. Someone else may have changed it since you last
		had a connection.
	</p>

	<h2>What needs a connection</h2>
	<p>Adding or changing anything needs a connection.</p>
	<p>
		That includes adding, editing, and deleting bills. It also includes marking a month settled and
		reopening a month.
	</p>
	<p>It also includes Sync now and every change to an account.</p>
	<p>Wait until you have a connection, then make the change.</p>
</HelpTopic>
