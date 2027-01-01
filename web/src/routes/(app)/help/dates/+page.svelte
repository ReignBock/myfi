<!-- Written by web/help.mjs from docs/user/src/start/dates.md. Edit that file, then run just gen. -->
<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Dates and times">
	<p>
		Every date in myFi shows its month, day, and year. You choose how dates and times look on
		Profile, under Dates and times.
	</p>

	<h2>Date format</h2>
	<p>Choose one of five formats. Each shows December 17, 2026 like this:</p>
	<ul>
		<li>Dec 17, 2026 (the first choice)</li>
		<li>17 Dec 2026</li>
		<li>12/17/2026</li>
		<li>17/12/2026</li>
		<li>2026-12-17</li>
	</ul>

	<h2>Clock</h2>
	<p>
		Choose a 12-hour or a 24-hour clock. A time 55 minutes after midnight shows as 12:55 AM on the
		12-hour clock and as 00:55 on the 24-hour clock. The 12-hour clock is the first choice.
	</p>

	<h2>Where the choices apply</h2>
	<p>
		myFi saves each choice as soon as you pick it. They apply to every screen, on every device you
		sign in on. Each person in the family chooses their own.
	</p>
	<p>Months on their own, such as November 2026 on Splits, show the month name and year.</p>

	<h2>Theme</h2>
	<p>
		To change how myFi looks, choose Auto, Light, or Dark under Theme on Profile. Auto follows your
		device's setting. On a wider screen, the theme button next to myFi at the top of the sidebar
		does the same: each click moves from Auto to Light, then Dark, then back to Auto.
	</p>
</HelpTopic>
