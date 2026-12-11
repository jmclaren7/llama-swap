<script lang="ts">
  import type { Model } from "../../lib/types";
  import { AliasError, aliasProblem, fetchAliases, saveAliases, type ModelAliases } from "../../lib/aliasApi";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { X } from "@lucide/svelte";
  import Tag from "../Tag.svelte";

  interface Props {
    model: Model;
  }

  let { model }: Props = $props();

  let saved = $state<ModelAliases | undefined>();
  let draft = $state<string[]>([]);
  let input = $state("");
  let loadError = $state("");
  let saveError = $state("");
  // Set when a save failed because another model holds one of the aliases;
  // the user can then choose to take it.
  let canMove = $state(false);
  let saving = $state(false);
  let justSaved = $state(false);

  // Aliases llama-swap reports for the model but that are not written under
  // its `aliases:` key (filters.setParamsByID keys). They cannot be edited here.
  let inherited = $derived((model.aliases ?? []).filter((a) => !(saved?.aliases ?? []).includes(a)));
  let dirty = $derived(
    saved !== undefined && (draft.length !== saved.aliases.length || draft.some((a, i) => a !== saved!.aliases[i])),
  );
  let problem = $derived(aliasProblem(input.trim(), model.id, draft));

  $effect(() => {
    const id = model.id;
    const controller = new AbortController();
    saved = undefined;
    loadError = "";
    saveError = "";
    canMove = false;
    justSaved = false;
    fetchAliases(id, controller.signal)
      .then((got) => {
        saved = got;
        draft = [...got.aliases];
      })
      .catch((e) => {
        if (!controller.signal.aborted) loadError = e instanceof Error ? e.message : String(e);
      });
    return () => controller.abort();
  });

  function add() {
    const alias = input.trim();
    if (alias === "" || problem !== "") return;
    draft = [...draft, alias];
    input = "";
    justSaved = false;
  }

  function remove(alias: string) {
    draft = draft.filter((a) => a !== alias);
    justSaved = false;
  }

  function reset() {
    draft = [...(saved?.aliases ?? [])];
    saveError = "";
    canMove = false;
  }

  async function save(move = false) {
    saving = true;
    saveError = "";
    canMove = false;
    try {
      saved = await saveAliases(model.id, draft, move);
      draft = [...saved.aliases];
      justSaved = true;
    } catch (e) {
      saveError = e instanceof Error ? e.message : String(e);
      canMove = e instanceof AliasError && e.conflict && saveError.includes("belongs to model");
    } finally {
      saving = false;
    }
  }
</script>

<Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
  <Card.Header class="border-b px-4 py-2">
    <Card.Title class="text-sm font-semibold">Aliases</Card.Title>
  </Card.Header>
  <Card.Content class="flex flex-col gap-3 p-3">
    {#if loadError}
      <span class="text-destructive text-sm">Could not read aliases: {loadError}</span>
    {:else if !saved}
      <span class="text-muted-foreground text-sm">Loading…</span>
    {:else}
      {#if draft.length === 0 && inherited.length === 0}
        <span class="text-muted-foreground text-sm">No aliases. Requests must use the model ID.</span>
      {:else}
        <div class="flex flex-wrap items-center gap-1.5">
          {#each draft as alias (alias)}
            <Tag class="inline-flex items-center gap-1 font-mono">
              {alias}
              {#if saved.editable}
                <button
                  type="button"
                  class="hover:text-foreground -mr-1 rounded p-0.5"
                  onclick={() => remove(alias)}
                  disabled={saving}
                  aria-label={`Remove alias ${alias}`}
                >
                  <X class="size-3" />
                </button>
              {/if}
            </Tag>
          {/each}
          {#each inherited as alias (alias)}
            <span title="Set by filters.setParamsByID in the config; not editable here">
              <Tag class="font-mono opacity-70">{alias}</Tag>
            </span>
          {/each}
        </div>
      {/if}

      {#if saved.editable}
        <form
          class="flex flex-wrap items-start gap-2"
          onsubmit={(e) => {
            e.preventDefault();
            add();
          }}
        >
          <div class="flex min-w-[14rem] flex-1 flex-col gap-1">
            <Input
              type="text"
              class="h-8 font-mono text-sm"
              placeholder="Add an alias"
              aria-label="New alias"
              aria-invalid={problem !== ""}
              bind:value={input}
              disabled={saving}
            />
            {#if problem}
              <span class="text-destructive text-xs">{problem}</span>
            {/if}
          </div>
          <Button type="submit" variant="secondary" size="sm" disabled={saving || input.trim() === "" || problem !== ""}>
            Add
          </Button>
        </form>

        {#if dirty}
          <div class="flex flex-wrap items-center gap-2">
            <Button size="sm" onclick={() => save()} disabled={saving}>
              {saving ? "Saving…" : "Save"}
            </Button>
            <Button variant="ghost" size="sm" onclick={reset} disabled={saving}>Discard</Button>
            <span class="text-muted-foreground text-xs">
              Saving reloads the configuration, which unloads every running model.
            </span>
          </div>
        {/if}

        {#if saveError}
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-destructive text-sm">{saveError}</span>
            {#if canMove}
              <Button variant="secondary" size="sm" onclick={() => save(true)} disabled={saving}>
                Move it here
              </Button>
            {/if}
          </div>
        {:else if justSaved && !dirty}
          <span class="text-muted-foreground text-xs">
            Saved to {saved.source}. The configuration is reloading.
          </span>
        {/if}
      {:else if saved.reason}
        <span class="text-muted-foreground text-xs">Read-only: {saved.reason}</span>
      {/if}
    {/if}
  </Card.Content>
</Card.Root>
