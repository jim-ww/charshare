<script lang="ts">
	import { getNotifications, dismissNotification } from "$lib/state/notifications.svelte";

	const kindToAlertClass: Record<string, string> = {
		info: "alert-info",
		success: "alert-success",
		warning: "alert-warning",
		error: "alert-error",
	};

	function handleAction(id: string, onClick: () => void) {
		onClick();
		dismissNotification(id);
	}
</script>

<!-- Below the navigation and the bar of a chat, which stay usable that way. -->
<div class="toast toast-top toast-end top-34! z-[60] max-w-[calc(100vw-2rem)] whitespace-normal sm:top-28! sm:max-w-md">
	{#each getNotifications() as notification (notification.id)}
		<div class="alert {kindToAlertClass[notification.kind]} shadow-lg">
			<span>{notification.message}</span>
			{#if notification.action}
				{@const action = notification.action}
				<button
					type="button"
					class="btn btn-sm"
					onclick={() => handleAction(notification.id, action.onClick)}
				>
					{action.label}
				</button>
			{/if}
			<button
				type="button"
				class="btn btn-sm btn-ghost"
				aria-label="Dismiss"
				onclick={() => dismissNotification(notification.id)}
			>
				✕
			</button>
		</div>
	{/each}
</div>
