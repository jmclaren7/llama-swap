<script lang="ts">
  import { Input } from "$lib/components/ui/input/index.js";
  import { Label } from "$lib/components/ui/label/index.js";
  import {
    featuredOptions,
    groupOptions,
    optionChoices,
    optionProblem,
    type ModelOption,
  } from "../../lib/configApi";

  interface Props {
    options: ModelOption[];
    /** What the form holds, by option key. An option that is absent or "" is left to the server's default. */
    values: Record<string, string>;
    /** What the cmd sets now, to mark what the form changes. */
    base: Record<string, string>;
    /** Feature keys of the model's file, which decide the options shown first. */
    features?: string[];
    /** Values to offer while typing a text option, by option key. */
    suggestions?: Record<string, string[]>;
    /** Distinguishes the field IDs of two forms on one page. */
    idPrefix: string;
    onchange: () => void;
  }

  let { options, values = $bindable(), base, features = [], suggestions = {}, idPrefix, onchange }: Props = $props();

  let featured = $derived(featuredOptions(options, features));
  let groups = $derived(groupOptions(options.filter((o) => !featured.includes(o))));

  function isChanged(option: ModelOption): boolean {
    return (values[option.key] ?? "").trim() !== (base[option.key] ?? "");
  }

  function setCount(group: ModelOption[]): number {
    return group.filter((o) => (values[o.key] ?? "").trim() !== "").length;
  }

  function defaultLabel(option: ModelOption): string {
    return option.default ? `Default (${option.default})` : "Default";
  }
</script>

{#snippet field(option: ModelOption)}
  {@const id = `${idPrefix}-option-${option.key}`}
  {@const current = values[option.key] ?? ""}
  {@const problem = optionProblem(option, current)}
  {@const offered = option.kind === "text" ? (suggestions[option.key] ?? []) : []}
  <div class="flex flex-col gap-1">
    <Label for={id} class="text-xs">
      {option.label}
      {#if isChanged(option)}
        <span class="text-primary" title="Differs from what the cmd sets now">•</span>
      {/if}
    </Label>
    {#if option.kind === "choice" || option.kind === "switch"}
      <select
        {id}
        class="border-input bg-background focus-visible:ring-ring/50 h-8 w-full rounded-md border px-2 text-sm outline-none focus-visible:ring-[3px]"
        value={current}
        onchange={(e) => {
          values[option.key] = e.currentTarget.value;
          onchange();
        }}
      >
        <option value="">{defaultLabel(option)}</option>
        {#each optionChoices(option, current) as choice (choice.value)}
          <option value={choice.value}>{choice.label}</option>
        {/each}
      </select>
    {:else}
      <div class="flex items-center gap-2">
        <Input
          {id}
          type="text"
          inputmode={option.kind === "text" ? "text" : "decimal"}
          list={offered.length > 0 ? `${id}-list` : undefined}
          autocomplete="off"
          spellcheck={false}
          class="h-8 font-mono text-sm"
          placeholder={option.default ? `default: ${option.default}` : "default"}
          value={current}
          aria-invalid={problem !== ""}
          oninput={(e) => {
            values[option.key] = e.currentTarget.value;
            onchange();
          }}
        />
        {#if offered.length > 0}
          <datalist id="{id}-list">
            {#each offered as value (value)}
              <option {value}></option>
            {/each}
          </datalist>
        {/if}
        {#if option.unit}
          <span class="text-muted-foreground text-xs">{option.unit}</span>
        {/if}
      </div>
    {/if}
    {#if problem}
      <span class="text-destructive text-xs">{problem}</span>
    {:else if option.help}
      <span class="text-muted-foreground text-xs">{option.help}</span>
    {/if}
    <span class="text-muted-foreground/70 font-mono text-[0.625rem]">{option.flags[0]}</span>
  </div>
{/snippet}

<div class="flex flex-col gap-3">
  {#if featured.length > 0}
    <div class="grid gap-3 sm:grid-cols-2">
      {#each featured as option (option.key)}
        {@render field(option)}
      {/each}
    </div>
  {/if}

  {#each groups as group (group.group)}
    {@const count = setCount(group.options)}
    <details class="rounded-md border">
      <summary class="cursor-pointer px-3 py-2 text-sm font-medium select-none">
        {group.group}
        {#if count > 0}
          <span class="text-muted-foreground ml-1 text-xs font-normal">{count} set</span>
        {/if}
      </summary>
      <div class="grid gap-3 border-t p-3 sm:grid-cols-2">
        {#each group.options as option (option.key)}
          {@render field(option)}
        {/each}
      </div>
    </details>
  {/each}
</div>
