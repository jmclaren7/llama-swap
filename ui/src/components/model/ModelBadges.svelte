<script lang="ts">
  import type { CapabilityBadge } from "../../lib/capabilities";
  import { badgeClass } from "../../lib/capabilities";
  import Tag from "../Tag.svelte";

  interface Props {
    badges: CapabilityBadge[];
    class?: string;
  }

  let { badges, class: className = "" }: Props = $props();
</script>

{#if badges.length > 0}
  <div class={`flex min-w-0 flex-wrap items-center gap-1 ${className}`}>
    {#each badges as badge (badge.key)}
      <span title={badge.title}>
        <Tag class={`px-1.5 text-[0.625rem] ${badgeClass(badge)}`}>{badge.label}</Tag>
      </span>
    {/each}
  </div>
{/if}
