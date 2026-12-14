<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Label } from "$lib/components/ui/label/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import {
    addModel,
    capacityHint,
    draftModel,
    formatBytes,
    type AddModelRequest,
    type ModelDraft,
  } from "../../lib/downloadsApi";
  import {
    componentBase,
    componentChanges,
    engineFeatures,
    listModelOptions,
    optionChanges,
    optionProblem,
    optionSuggestions,
    optionsForEngine,
    takesProjector,
    type ModelOption,
  } from "../../lib/configApi";
  import { models } from "../../stores/api";
  import ModelOptionsForm from "../model/ModelOptionsForm.svelte";
  import ProjectorField from "../model/ProjectorField.svelte";
  import ComponentFields from "../model/ComponentFields.svelte";

  interface Props {
    /** Path of the file, relative to the models directory. */
    file: string;
    /** The model to copy, when the caller knows it. The server suggests one otherwise. */
    initialFrom?: string;
    /** Feature keys of the file, which decide the options shown first. */
    features?: string[];
    onclose: () => void;
    onadded: (model: ModelDraft) => void;
  }

  let { file, initialFrom, features = [], onclose, onadded }: Props = $props();

  let draft = $state<ModelDraft | null>(null);
  let error = $state("");
  let pending = $state(true);
  let saving = $state(false);

  let id = $state("");
  // What the new model starts from: a model to copy, or a server to run it
  // with from scratch. One of them is "".
  let from = $state("");
  let server = $state("");
  let name = $state("");
  let description = $state("");
  let capacities = $state<Record<string, string>>({});
  let ttl = $state("");
  let optionValues = $state<Record<string, string>>({});
  let catalog = $state<ModelOption[]>([]);
  // The projector the server suggests for the copied model, and the one
  // chosen. Only a choice that differs is sent, so a plain copy stays one.
  let suggestedProjector = $state("");
  let projector = $state("");
  // The same for an image model's files.
  let suggestedComponents = $state<Record<string, string>>({});
  let components = $state<Record<string, string>>({});

  // What the copied model's cmd sets and its ttl: the starting point for the
  // options, and what a value has to differ from to be sent.
  let template = $derived($models.find((m) => m.id === from));
  let baseOptions = $derived(template?.info?.options ?? {});
  let baseTTL = $derived(template?.ttl ?? 0);
  // The new model runs the copied model's server, with that server's options.
  let options = $derived(optionsForEngine(catalog, draft?.engine));
  let shownFeatures = $derived(engineFeatures(draft?.engine, template?.info?.capabilities, features));
  let suggestions = $derived(optionSuggestions(draft?.voices));

  // Every keystroke asks the server for the draft again, so an answer is
  // only used while it is still the latest one asked for.
  let sequence = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;

  function capacityValue(text: string): number | undefined {
    return /^\d+$/.test(text.trim()) ? Number(text.trim()) : undefined;
  }

  let capacityProblem = $derived(
    Object.entries(capacities).some(([, text]) => capacityValue(text) === undefined) ? "A capacity must be a whole number." : "",
  );
  let ttlProblem = $derived(/^\d*$/.test(ttl.trim()) ? "" : "Unload after must be a whole number of seconds.");
  let optionsProblem = $derived(
    options.map((option) => optionProblem(option, optionValues[option.key] ?? "")).find((p) => p !== "") ?? "",
  );
  let problem = $derived(error || capacityProblem || ttlProblem || optionsProblem || draft?.problem || "");
  let canSave = $derived(draft?.block !== undefined && draft.block !== "" && problem === "" && !pending && !saving);

  function source(): Pick<AddModelRequest, "from" | "server"> {
    return server === "" ? { from } : { server };
  }

  function request(): AddModelRequest {
    const values: Record<string, number> = {};
    for (const [pool, text] of Object.entries(capacities)) {
      const value = capacityValue(text);
      if (value !== undefined) values[pool] = value;
    }
    const wanted: AddModelRequest = { file, ...source(), id: id.trim(), name: name.trim(), description: description.trim(), capacities: values };
    if (/^\d+$/.test(ttl.trim()) && Number(ttl.trim()) !== baseTTL) wanted.ttl = Number(ttl.trim());
    const changed = optionChanges(baseOptions, optionValues);
    if (Object.keys(changed).length > 0) wanted.options = changed;
    if (projector !== suggestedProjector) wanted.projector = projector;
    const files = componentChanges(suggestedComponents, components);
    if (Object.keys(files).length > 0) wanted.components = files;
    return wanted;
  }

  // The options and ttl start from the copied model's, so they follow it
  // when another model is chosen.
  function adoptTemplate(id: string) {
    const model = $models.find((m) => m.id === id);
    optionValues = { ...(model?.info?.options ?? {}) };
    ttl = String(model?.ttl ?? 0);
  }

  // adopt says which fields the server's suggestions replace: all of them
  // when the panel opens, the ones that follow the copied model when that
  // changes, and none while the user is typing.
  async function load(wanted: AddModelRequest, adopt: "all" | "template" | "none") {
    const mine = ++sequence;
    pending = true;
    try {
      const got = await draftModel(wanted);
      if (mine !== sequence) return;
      draft = got;
      error = "";
      if (adopt === "all") {
        id = got.id;
        name = got.name;
      }
      if (adopt !== "none") {
        from = got.from;
        server = got.server ?? "";
        adoptTemplate(got.from);
        description = got.description;
        capacities = Object.fromEntries(got.capacities.map((c) => [c.pool, String(c.value)]));
        suggestedProjector = got.projector || got.projector_path || "";
        projector = suggestedProjector;
        suggestedComponents = componentBase(got.component_slots ?? []);
        components = { ...suggestedComponents };
      }
    } catch (cause) {
      if (mine !== sequence) return;
      error = cause instanceof Error ? cause.message : String(cause);
    } finally {
      if (mine === sequence) pending = false;
    }
  }

  // Menu values carry their kind, because a model ID and a path could be
  // the same text.
  const copyPrefix = "copy:";
  const serverPrefix = "server:";
  let start = $derived(server !== "" ? serverPrefix + server : from !== "" ? copyPrefix + from : "");

  function chooseStart(value: string) {
    clearTimeout(timer);
    from = value.startsWith(copyPrefix) ? value.slice(copyPrefix.length) : "";
    server = value.startsWith(serverPrefix) ? value.slice(serverPrefix.length) : "";
    void load({ file, ...source(), id: id.trim(), name: name.trim() }, "template");
  }

  function edited() {
    clearTimeout(timer);
    pending = true;
    timer = setTimeout(() => void load(request(), "none"), 350);
  }

  async function save() {
    if (!canSave) return;
    saving = true;
    error = "";
    try {
      onadded(await addModel(request()));
    } catch (cause) {
      error = cause instanceof Error ? cause.message : String(cause);
    } finally {
      saving = false;
    }
  }

  onMount(() => {
    void load({ file, from: initialFrom }, "all");
    listModelOptions().then(
      (options) => (catalog = options),
      // Without the catalog the panel still adds a plain copy.
      () => (catalog = []),
    );
  });
  onDestroy(() => {
    sequence++;
    clearTimeout(timer);
  });
</script>

<div class="mt-2 w-full rounded-md border bg-muted/30 p-3">
  <div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
    <h5 class="text-sm font-semibold">Add to the configuration</h5>
    {#if draft}
      <span class="text-xs text-muted-foreground">{formatBytes(draft.size)} in all</span>
    {/if}
  </div>

  {#if !draft}
    <p class="text-sm {error ? 'text-destructive' : 'text-muted-foreground'}">{error || "Working it out…"}</p>
    <div class="mt-3">
      <Button variant="ghost" size="sm" onclick={onclose}>Close</Button>
    </div>
  {:else}
    <form
      class="grid gap-3 sm:grid-cols-2"
      onsubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <div class="flex flex-col gap-1">
        <Label for="add-model-id" class="text-xs">Model ID</Label>
        <Input id="add-model-id" type="text" class="h-8 font-mono text-sm" bind:value={id} oninput={edited} />
      </div>

      <div class="flex min-w-0 flex-col gap-1">
        <Label for="add-model-from" class="text-xs">Start from</Label>
        {#if draft.templates.length > 0 || draft.servers.length > 0}
          <Select.Root type="single" value={start} onValueChange={chooseStart}>
            <Select.Trigger id="add-model-from" size="sm" class="h-8 w-full font-mono text-sm">
              <span class="truncate" title={server || undefined}>
                {server !== "" ? `New: ${server}` : from || "Choose a model"}
              </span>
            </Select.Trigger>
            <Select.Content>
              {#if draft.templates.length > 0}
                <Select.Group>
                  <Select.Label>Copy the settings of</Select.Label>
                  {#each draft.templates as template (template.id)}
                    <Select.Item value={copyPrefix + template.id}>
                      <span class="font-mono">{template.id}</span>
                      {#if template.name}
                        <span class="text-xs text-muted-foreground">{template.name}</span>
                      {/if}
                    </Select.Item>
                  {/each}
                </Select.Group>
              {/if}
              {#if draft.servers.length > 0}
                <Select.Group>
                  <Select.Label>New, with default settings</Select.Label>
                  {#each draft.servers as path (path)}
                    <Select.Item value={serverPrefix + path}>
                      <span class="font-mono">{path}</span>
                    </Select.Item>
                  {/each}
                </Select.Group>
              {/if}
            </Select.Content>
          </Select.Root>
        {:else}
          <span class="text-sm text-muted-foreground">No model can be copied.</span>
        {/if}
      </div>

      <div class="flex flex-col gap-1">
        <Label for="add-model-name" class="text-xs">Name</Label>
        <Input id="add-model-name" type="text" class="h-8 text-sm" bind:value={name} oninput={edited} />
      </div>

      <div class="flex flex-col gap-1">
        <Label for="add-model-description" class="text-xs">Description</Label>
        <Input id="add-model-description" type="text" class="h-8 text-sm" bind:value={description} oninput={edited} />
      </div>

      {#each draft.capacities as capacity (capacity.pool)}
        {@const value = capacityValue(capacities[capacity.pool] ?? "")}
        <div class="flex flex-col gap-1 sm:col-span-2">
          <Label for="add-model-capacity-{capacity.pool}" class="text-xs">
            Capacity taken from pool <code class="font-mono">{capacity.pool}</code>
          </Label>
          <Input
            id="add-model-capacity-{capacity.pool}"
            type="text"
            inputmode="numeric"
            class="h-8 w-40 font-mono text-sm"
            bind:value={capacities[capacity.pool]}
            oninput={edited}
          />
          {#if value !== undefined}
            <span class="text-xs text-muted-foreground">{capacityHint(capacity, value, draft.from)}</span>
          {/if}
        </div>
      {/each}

      <div class="flex flex-col gap-1 sm:col-span-2">
        <Label for="add-model-ttl" class="text-xs">Unload after</Label>
        <div class="flex items-center gap-2">
          <Input id="add-model-ttl" type="text" inputmode="numeric" class="h-8 w-40 font-mono text-sm" bind:value={ttl} oninput={edited} />
          <span class="text-xs text-muted-foreground">seconds idle; 0 keeps it loaded</span>
        </div>
      </div>

      {#if draft.from && draft.component_slots}
        <ComponentFields
          slots={draft.component_slots}
          files={draft.component_files}
          bind:values={components}
          base={suggestedComponents}
          idPrefix="add-model"
          onchange={edited}
        />
      {:else if (draft.from || draft.server) && takesProjector(draft.engine)}
        <ProjectorField bind:value={projector} base={suggestedProjector} choices={draft.projectors} idPrefix="add-model" onchange={edited} />
        {#if draft.projector_note && projector === suggestedProjector}
          <p class="text-xs text-amber-700 sm:col-span-2 dark:text-amber-400">{draft.projector_note}</p>
        {/if}
      {/if}

      <!-- Enter in a field saves, like the button below. -->
      <button type="submit" class="hidden" tabindex="-1" aria-hidden="true"></button>
    </form>

    {#if draft.server}
      <p class="mt-3 text-xs text-muted-foreground">
        The model runs on <code class="font-mono">{draft.server}</code> with its default settings and the options below.
        By default llama-server sizes the context to the memory that is free.
      </p>
    {:else if draft.from}
      <p class="mt-3 text-xs text-muted-foreground">
        The command and every other setting are copied from <code class="font-mono">{draft.from}</code>, with the model file
        swapped and the options below applied. Adding the same file again with other options gives it a second
        configuration.
      </p>
    {/if}

    {#if options.length > 0 && (draft.from || draft.server)}
      <div class="mt-3">
        <ModelOptionsForm
          {options}
          bind:values={optionValues}
          base={baseOptions}
          features={shownFeatures}
          {suggestions}
          idPrefix="add-model"
          onchange={edited}
        />
      </div>
    {/if}

    {#if problem}
      <p class="mt-3 text-sm text-destructive">{problem}</p>
    {/if}

    {#if draft.block && !error && !capacityProblem && !ttlProblem && !optionsProblem}
      <p class="mt-3 text-xs text-muted-foreground">
        This is added to <code class="font-mono">{draft.source}</code>:
      </p>
      <pre
        class="mt-1 overflow-x-auto rounded-md border bg-background p-3 font-mono text-xs {pending ? 'opacity-60' : ''}"
        aria-label="The block that will be added">{draft.block}</pre>
    {/if}

    <div class="mt-3 flex items-center gap-2">
      <Button size="sm" disabled={!canSave} onclick={save}>{saving ? "Adding…" : "Add model"}</Button>
      <Button variant="ghost" size="sm" onclick={onclose} disabled={saving}>Cancel</Button>
    </div>
  {/if}
</div>
