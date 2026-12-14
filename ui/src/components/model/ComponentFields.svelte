<script lang="ts">
  import { Label } from "$lib/components/ui/label/index.js";
  import type { ComponentFile, ComponentSlot } from "../../lib/configApi";
  import { formatBytes } from "../../lib/downloadsApi";

  interface Props {
    slots: ComponentSlot[];
    /** Absent when llama-swap runs without -models-dir, where the files are picked from. */
    files?: ComponentFile[];
    /** By role: a file relative to the models directory, the full path of one kept from elsewhere, or "" for none. */
    values: Record<string, string>;
    /** What the cmd names now, to mark a change. */
    base: Record<string, string>;
    /** Distinguishes the field IDs of two forms on one page. */
    idPrefix: string;
    onchange: () => void;
  }

  let { slots, files, values = $bindable(), base, idPrefix, onchange }: Props = $props();

  // A file outside the models directory cannot be picked, only kept.
  function kept(role: string): string {
    const start = base[role] ?? "";
    return start !== "" && !(files ?? []).some((f) => f.file === start) ? start : "";
  }
</script>

{#each slots as slot (slot.role)}
  {@const id = `${idPrefix}-component-${slot.role}`}
  {@const outside = kept(slot.role)}
  <div class="flex flex-col gap-1">
    <Label for={id} class="text-xs">
      {slot.label}
      {#if (values[slot.role] ?? "") !== (base[slot.role] ?? "")}
        <span class="text-primary" title="Differs from what the cmd loads now">•</span>
      {/if}
    </Label>
    {#if files === undefined}
      <span class="text-sm break-all">{base[slot.role] || "None"}</span>
    {:else}
      <select
        {id}
        class="border-input bg-background focus-visible:ring-ring/50 h-8 w-full rounded-md border px-2 text-sm outline-none focus-visible:ring-[3px]"
        value={values[slot.role] ?? ""}
        onchange={(e) => {
          values[slot.role] = e.currentTarget.value;
          onchange();
        }}
      >
        <option value="">None</option>
        {#if outside}
          <option value={outside}>{outside} (outside the models directory)</option>
        {/if}
        {#each files as file (file.file)}
          <option value={file.file}>{file.file} ({formatBytes(file.size)})</option>
        {/each}
      </select>
    {/if}
  </div>
{/each}
<p class="text-muted-foreground text-xs sm:col-span-2">
  {#if files === undefined}
    Choosing these files needs llama-swap started with <code class="font-mono">-models-dir</code>.
  {:else}
    An image model loads these files beside its diffusion model. Every model file in the models directory is listed,
    because a file does not say what it is for: take the ones the model's page names.
  {/if}
</p>
