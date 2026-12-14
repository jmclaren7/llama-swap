<script lang="ts">
  import { Label } from "$lib/components/ui/label/index.js";
  import { isOutsideProjector, projectorLabel, type ProjectorChoice } from "../../lib/configApi";
  import { formatBytes } from "../../lib/downloadsApi";

  interface Props {
    /** A file relative to the models directory, the full path of a projector kept from elsewhere, or "" for none. */
    value: string;
    /** What the cmd loads now, to mark a change. */
    base: string;
    /** Absent when llama-swap runs without -models-dir, where a projector is picked from. */
    choices?: ProjectorChoice[];
    /** Distinguishes the field IDs of two forms on one page. */
    idPrefix: string;
    onchange: () => void;
  }

  let { value = $bindable(), base, choices, idPrefix, onchange }: Props = $props();

  let id = $derived(`${idPrefix}-projector`);
  let list = $derived(choices ?? []);
  // A projector outside the models directory cannot be picked, only kept.
  let kept = $derived(isOutsideProjector(base, list) ? base : "");
  let chosen = $derived(list.find((c) => c.file === value));
</script>

<div class="flex flex-col gap-1 sm:col-span-2">
  <Label for={id} class="text-xs">
    Projector
    {#if value !== base}
      <span class="text-primary" title="Differs from what the cmd loads now">•</span>
    {/if}
  </Label>
  {#if choices === undefined}
    <span class="text-sm break-all">{base || "None"}</span>
    <span class="text-muted-foreground text-xs">
      Choosing a projector needs llama-swap started with <code class="font-mono">-models-dir</code>.
    </span>
  {:else}
    <select
      {id}
      class="border-input bg-background focus-visible:ring-ring/50 h-8 w-full rounded-md border px-2 text-sm outline-none focus-visible:ring-[3px] sm:max-w-xl"
      {value}
      onchange={(e) => {
        value = e.currentTarget.value;
        onchange();
      }}
    >
      <option value="">None: text only</option>
      {#if kept}
        <option value={kept}>{kept} (outside the models directory)</option>
      {/if}
      {#each list as choice (choice.file)}
        <option value={choice.file} disabled={choice.fit === "no"}>{projectorLabel(choice)}</option>
      {/each}
    </select>
    <span class="text-muted-foreground text-xs">
      {#if chosen && value !== base}
        Gives the model image or audio input. It is loaded beside the model and takes at least its own size in memory ({formatBytes(
          chosen.size,
        )}), so raise the capacity to match.
      {:else if chosen?.fit === "maybe"}
        This projector has the right size for the model but was not made for it, so its input may be read badly.
      {:else if list.length === 0}
        No projector file is in the models directory. A model that takes images or audio has one in its repository,
        listed under Projectors on the Downloads page.
      {:else}
        The file a model needs to take images or audio, loaded with <code class="font-mono">--mmproj</code>.
      {/if}
    </span>
  {/if}
</div>
