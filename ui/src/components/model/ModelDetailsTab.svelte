<script lang="ts">
  import type { Model } from "../../lib/types";
  import { capabilityLabels, formatContextLength, knownCapabilities } from "../../lib/capabilities";
  import { formatBytes } from "../../lib/downloadsApi";
  import * as Card from "$lib/components/ui/card/index.js";
  import Tag from "../Tag.svelte";
  import ModelAliasesCard from "./ModelAliasesCard.svelte";

  interface Props {
    model: Model;
  }

  let { model }: Props = $props();

  // Each capability with whether the running server reported it, or only the
  // model's cmd turns it on.
  let capabilities = $derived(
    Object.keys(knownCapabilities(model)).map((key) => ({
      key,
      reported: !!(model.capabilities as Record<string, boolean> | undefined)?.[key],
    })),
  );
  let anyExpected = $derived(capabilities.some((c) => !c.reported));

  let info = $derived(model.info);
  let file = $derived(info?.file);

  // Label and value rows of the "How it runs" card; empty values are left out.
  let facts = $derived.by(() => {
    const rows: [string, string][] = [];
    const add = (label: string, value: string | undefined) => {
      if (value) rows.push([label, value]);
    };
    const isImage = info?.engine === "sd-server";
    const isAudio = info?.engine === "audiocpp_server";
    add("Runs on", isImage ? "sd-server (stable-diffusion.cpp)" : isAudio ? "audiocpp_server (audio.cpp)" : undefined);
    add(isImage ? "Diffusion model" : "File", info?.path);
    for (const component of info?.components ?? []) add(component.label, component.path);
    const hears = info?.features?.some((f) => f.key === "audio_in" && !f.off);
    const sees = info?.capabilities?.includes("vision");
    add(hears ? (sees ? "Vision and audio projector" : "Audio projector") : "Vision projector", info?.projector);
    add("Family", file?.family);
    add("Default voice", isAudio ? info?.options?.["audio-voice-id"] : undefined);
    add("Architecture", isAudio ? undefined : file?.architecture);
    add("Parameters", file?.size_label);
    add("Quantization", file?.quant);
    if (file?.experts) {
      add("Experts", file.experts_used ? `${file.experts}, ${file.experts_used} used per token` : String(file.experts));
    }
    const loaded = model.context_length ?? 0;
    if (loaded > 0) add("Context", `${formatContextLength(loaded)} (${loaded.toLocaleString()} tokens), reported by the server`);
    else if (info?.context) add("Context", `${formatContextLength(info.context)} (${info.context.toLocaleString()} tokens), from the cmd`);
    if (file?.train_context) add("Trained context", `${formatContextLength(file.train_context)} (${file.train_context.toLocaleString()} tokens)`);
    for (const [pool, value] of Object.entries(model.capacities ?? {})) {
      add(`Capacity: ${pool}`, `${value.toLocaleString()} (${formatBytes(value * 1024 * 1024)} if the pool is in MiB)`);
    }
    add("Unload after", model.ttl ? `${model.ttl.toLocaleString()} s idle` : undefined);
    return rows;
  });
</script>

<Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
  <Card.Header class="border-b px-4 py-2">
    <Card.Title class="text-sm font-semibold">Capabilities</Card.Title>
  </Card.Header>
  <Card.Content class="p-3">
    {#if capabilities.length === 0}
      <span class="text-muted-foreground text-sm">
        No capabilities reported.
        {#if !model.peerID}Load the model once and its server reports them.{/if}
      </span>
    {:else}
      <div class="flex flex-wrap gap-1.5">
        {#each capabilities as cap (cap.key)}
          <Tag class={cap.reported ? "" : "border border-dashed border-current/40 bg-transparent"}>
            {capabilityLabels[cap.key] ?? cap.key}
          </Tag>
        {/each}
      </div>
      {#if anyExpected}
        <p class="text-muted-foreground mt-2 text-xs">
          A dashed outline is a capability the model's cmd turns on that its server has not confirmed yet. It is confirmed
          the next time the model is loaded.
        </p>
      {/if}
    {/if}
  </Card.Content>
</Card.Root>

{#if info}
  <Card.Root class="mt-3 shrink-0 gap-0 overflow-hidden py-0 sm:mt-4">
    <Card.Header class="border-b px-4 py-2">
      <Card.Title class="text-sm font-semibold">How it runs</Card.Title>
    </Card.Header>
    <Card.Content class="space-y-3 p-3">
      {#if info.features && info.features.length > 0}
        <ul class="space-y-1.5">
          {#each info.features as feature (feature.key)}
            <li class="flex flex-wrap items-baseline gap-x-2 text-sm">
              <Tag class={feature.off ? "border border-dashed border-current/40 bg-transparent" : ""}>
                {feature.off ? `${feature.label} off` : feature.label}
              </Tag>
              {#if feature.detail}
                <span class="text-muted-foreground min-w-0 flex-1 text-xs">{feature.detail}</span>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
      {#if facts.length > 0}
        <dl class="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-sm">
          {#each facts as [label, value] (label)}
            <dt class="text-muted-foreground">{label}</dt>
            <dd class="min-w-0 break-all">{value}</dd>
          {/each}
        </dl>
      {/if}
      {#if info.path && !file}
        <p class="text-muted-foreground text-xs">The model file could not be read, so what it contains is not shown.</p>
      {/if}
    </Card.Content>
  </Card.Root>
{/if}

<!-- Peer models are defined on another llama-swap; their aliases are not in this config. -->
{#if !model.peerID}
  <div class="mt-3 sm:mt-4">
    <ModelAliasesCard {model} />
  </div>
{/if}
