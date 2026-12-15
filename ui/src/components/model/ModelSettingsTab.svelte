<script lang="ts">
  import { onDestroy } from "svelte";
  import { link, push } from "svelte-spa-router";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Label } from "$lib/components/ui/label/index.js";
  import * as Card from "$lib/components/ui/card/index.js";
  import type { Model } from "../../lib/types";
  import {
    audioEngine,
    componentBase,
    componentChanges,
    engineFeatures,
    engineName,
    fetchModelSettings,
    imageEngine,
    listModelOptions,
    optionChanges,
    optionProblem,
    optionSuggestions,
    optionsForEngine,
    projectorBase,
    takesProjector,
    removeModel,
    savedNote,
    stopNote,
    updateModel,
    type ModelChange,
    type ModelOption,
    type ModelSettings,
    type ModelUpdate,
  } from "../../lib/configApi";
  import { DownloadError, fetchDownloads, type ModelDraft } from "../../lib/downloadsApi";
  import ModelOptionsForm from "./ModelOptionsForm.svelte";
  import ProjectorField from "./ProjectorField.svelte";
  import ComponentFields from "./ComponentFields.svelte";
  import AddModelPanel from "../downloads/AddModelPanel.svelte";

  interface Props {
    model: Model;
  }

  let { model }: Props = $props();

  let settings = $state<ModelSettings | null>(null);
  let catalog = $state<ModelOption[]>([]);
  let loadError = $state("");
  // Editing is off when llama-swap runs without -edit-config.
  let disabled = $state(false);

  let name = $state("");
  let description = $state("");
  let ttl = $state("");
  let capacities = $state<Record<string, string>>({});
  let optionValues = $state<Record<string, string>>({});
  // What the form started from, so only what the user changed is sent.
  let baseOptions = $state<Record<string, string>>({});
  let projector = $state("");
  let baseProjector = $state("");
  let components = $state<Record<string, string>>({});
  let baseComponents = $state<Record<string, string>>({});

  let preview = $state<ModelChange | null>(null);
  let problem = $state("");
  let pending = $state(false);
  let saving = $state(false);
  let saved = $state("");

  let removing = $state<"" | "confirm" | "busy">("");
  let removeProblem = $state("");
  // From the dry run of a removal: whether it would stop the loaded model.
  let removeStops = $state(false);

  let loaded = $derived(model.state !== "stopped");

  // Adding the same file again needs its path inside the models directory.
  let modelsDir = $state("");
  let canAdd = $state(false);
  let adding = $state(false);
  let added = $state<ModelDraft | null>(null);

  let sequence = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;

  // An image model and an audio model each run another server, with its own
  // options and files.
  let isImage = $derived(settings?.engine === imageEngine);
  let isAudio = $derived(settings?.engine === audioEngine);
  let options = $derived(optionsForEngine(catalog, settings?.engine));
  let features = $derived(
    engineFeatures(
      settings?.engine,
      model.info?.capabilities,
      (model.info?.file?.features ?? []).map((f) => f.key),
    ),
  );
  let suggestions = $derived(optionSuggestions(settings?.voices));
  let relativeFile = $derived.by(() => {
    const path = model.info?.path ?? "";
    if (modelsDir === "" || !path.startsWith(modelsDir + "/")) return "";
    return path.slice(modelsDir.length + 1);
  });

  function whole(text: string): number | undefined {
    return /^\d+$/.test(text.trim()) ? Number(text.trim()) : undefined;
  }

  let fieldProblem = $derived.by(() => {
    if (whole(ttl) === undefined) return "Unload after must be a whole number of seconds.";
    if (Object.values(capacities).some((text) => whole(text) === undefined)) return "A capacity must be a whole number.";
    return options.map((option) => optionProblem(option, optionValues[option.key] ?? "")).find((p) => p !== "") ?? "";
  });

  function changes(): ModelUpdate {
    const update: ModelUpdate = {};
    if (!settings) return update;
    if (name.trim() !== settings.name) update.name = name.trim();
    if (description.trim() !== settings.description) update.description = description.trim();
    const seconds = whole(ttl);
    if (seconds !== undefined && seconds !== settings.ttl) update.ttl = seconds;
    const pools: Record<string, number> = {};
    for (const capacity of settings.capacities) {
      const value = whole(capacities[capacity.pool] ?? "");
      if (value !== undefined && value !== capacity.value) pools[capacity.pool] = value;
    }
    if (Object.keys(pools).length > 0) update.capacities = pools;
    const changed = optionChanges(baseOptions, optionValues);
    if (Object.keys(changed).length > 0) update.options = changed;
    if (projector !== baseProjector) update.projector = projector;
    const files = componentChanges(baseComponents, components);
    if (Object.keys(files).length > 0) update.components = files;
    return update;
  }

  let dirty = $derived(settings !== null && Object.keys(changes()).length > 0);
  let canSave = $derived(dirty && !pending && !saving && problem === "" && fieldProblem === "" && preview?.changed === true);

  function adopt(got: ModelSettings) {
    settings = got;
    name = got.name;
    description = got.description;
    ttl = String(got.ttl);
    capacities = Object.fromEntries(got.capacities.map((c) => [c.pool, String(c.value)]));
    baseOptions = { ...got.options };
    optionValues = { ...baseOptions };
    baseProjector = projectorBase(got.projector, got.projectors?.current ?? "");
    projector = baseProjector;
    baseComponents = componentBase(got.component_slots ?? []);
    components = { ...baseComponents };
    preview = null;
    problem = "";
  }

  async function load(id: string) {
    const mine = ++sequence;
    try {
      const got = await fetchModelSettings(id);
      if (mine !== sequence) return;
      adopt(got);
      loadError = "";
      disabled = false;
    } catch (cause) {
      if (mine !== sequence) return;
      settings = null;
      disabled = cause instanceof DownloadError && cause.status === 403;
      loadError = cause instanceof Error ? cause.message : String(cause);
    }
  }

  // Asks the server what the change would write, without writing it.
  async function check() {
    const mine = ++sequence;
    const update = changes();
    if (Object.keys(update).length === 0 || fieldProblem !== "") {
      preview = null;
      problem = "";
      pending = false;
      return;
    }
    try {
      const got = await updateModel(model.id, update, true);
      if (mine !== sequence) return;
      preview = got;
      problem = "";
    } catch (cause) {
      if (mine !== sequence) return;
      preview = null;
      problem = cause instanceof Error ? cause.message : String(cause);
    } finally {
      if (mine === sequence) pending = false;
    }
  }

  function edited() {
    clearTimeout(timer);
    saved = "";
    pending = true;
    timer = setTimeout(() => void check(), 350);
  }

  async function save() {
    if (!canSave) return;
    saving = true;
    const stops = preview?.stops;
    try {
      const got = await updateModel(model.id, changes(), false);
      saved = got.changed ? savedNote(got.source, model.id, loaded, stops) : "Nothing to change.";
      // The config is reloaded a moment after it is written, and the model
      // list with it. The form starts over from what comes back.
      await new Promise((resolve) => setTimeout(resolve, 1500));
      await load(model.id);
    } catch (cause) {
      problem = cause instanceof Error ? cause.message : String(cause);
    } finally {
      saving = false;
    }
  }

  function reset() {
    if (settings) adopt(settings);
    saved = "";
  }

  async function askRemove() {
    removeProblem = "";
    try {
      const got = await removeModel(model.id, true);
      removeStops = got.stops == null ? loaded : got.stops.includes(model.id);
      removing = "confirm";
    } catch (cause) {
      removeProblem = cause instanceof Error ? cause.message : String(cause);
    }
  }

  async function remove() {
    removing = "busy";
    try {
      await removeModel(model.id, false);
      void push("/models");
    } catch (cause) {
      removeProblem = cause instanceof Error ? cause.message : String(cause);
      removing = "";
    }
  }

  // Loads again when the page moves to another model. The ID is derived so
  // that a status update, which replaces the model object, does not reset
  // the form.
  let modelId = $derived(model.id);
  $effect(() => {
    const id = modelId;
    adding = false;
    added = null;
    removing = "";
    saved = "";
    void load(id);
  });

  listModelOptions().then(
    (options) => (catalog = options),
    () => (catalog = []),
  );
  fetchDownloads().then(
    (status) => {
      modelsDir = status.dir ?? "";
      canAdd = status.can_add === true;
    },
    () => (canAdd = false),
  );

  onDestroy(() => {
    sequence++;
    clearTimeout(timer);
  });
</script>

{#if disabled}
  <Card.Root class="shrink-0 p-4">
    <p class="text-muted-foreground text-sm">
      Settings can be changed here when llama-swap is started with <code class="font-mono">-edit-config</code>.
    </p>
  </Card.Root>
{:else if !settings}
  <Card.Root class="shrink-0 p-4">
    <p class="text-sm {loadError ? 'text-destructive' : 'text-muted-foreground'}">{loadError || "Loading…"}</p>
  </Card.Root>
{:else}
  <Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
    <Card.Header class="border-b px-4 py-2">
      <Card.Title class="text-sm font-semibold">Settings</Card.Title>
      <Card.Description class="text-xs">
        Written to <code class="font-mono">{settings.source}</code>.
      </Card.Description>
    </Card.Header>
    <Card.Content class="p-3">
      {#if !settings.editable}
        <p class="text-muted-foreground text-sm">
          This model is written in a way the editor does not change: {settings.reason} Edit the config file instead.
        </p>
      {:else}
        <form
          class="grid gap-3 sm:grid-cols-2"
          onsubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <div class="flex flex-col gap-1">
            <Label for="model-settings-name" class="text-xs">Name</Label>
            <Input id="model-settings-name" type="text" class="h-8 text-sm" bind:value={name} oninput={edited} />
          </div>
          <div class="flex flex-col gap-1">
            <Label for="model-settings-description" class="text-xs">Description</Label>
            <Input id="model-settings-description" type="text" class="h-8 text-sm" bind:value={description} oninput={edited} />
          </div>
          <div class="flex flex-col gap-1">
            <Label for="model-settings-ttl" class="text-xs">Unload after</Label>
            <div class="flex items-center gap-2">
              <Input id="model-settings-ttl" type="text" inputmode="numeric" class="h-8 w-32 font-mono text-sm" bind:value={ttl} oninput={edited} />
              <span class="text-muted-foreground text-xs">seconds idle; 0 keeps it loaded</span>
            </div>
          </div>
          {#each settings.capacities as capacity (capacity.pool)}
            <div class="flex flex-col gap-1">
              <Label for="model-settings-capacity-{capacity.pool}" class="text-xs">
                Capacity taken from pool <code class="font-mono">{capacity.pool}</code>
              </Label>
              <Input
                id="model-settings-capacity-{capacity.pool}"
                type="text"
                inputmode="numeric"
                class="h-8 w-32 font-mono text-sm"
                bind:value={capacities[capacity.pool]}
                oninput={edited}
              />
            </div>
          {/each}
          {#if settings.component_slots}
            <ComponentFields
              slots={settings.component_slots}
              files={settings.component_files}
              bind:values={components}
              base={baseComponents}
              idPrefix="model-settings"
              onchange={edited}
            />
          {:else if model.info && takesProjector(settings.engine)}
            <ProjectorField
              bind:value={projector}
              base={baseProjector}
              choices={settings.projectors?.choices}
              idPrefix="model-settings"
              onchange={edited}
            />
          {/if}
          <button type="submit" class="hidden" tabindex="-1" aria-hidden="true"></button>
        </form>

        {#if options.length > 0 && model.info}
          <h4 class="mt-4 mb-2 text-sm font-semibold">{engineName(settings.engine)} options</h4>
          {#if isImage}
            <p class="text-muted-foreground mb-2 text-xs">
              The image settings are defaults. A request that names its own size, steps or seed gets those.
            </p>
          {:else if isAudio}
            <p class="text-muted-foreground mb-2 text-xs">
              The voice and the language are defaults. A request that names its own gets those.
            </p>
          {/if}
          <ModelOptionsForm
            {options}
            bind:values={optionValues}
            base={baseOptions}
            {features}
            {suggestions}
            idPrefix="model-settings"
            onchange={edited}
          />
        {/if}

        {#if fieldProblem || problem}
          <p class="text-destructive mt-3 text-sm">{fieldProblem || problem}</p>
        {/if}

        {#if preview?.changed && !fieldProblem}
          <p class="text-muted-foreground mt-3 text-xs">The model's block becomes:</p>
          <pre
            class="bg-background mt-1 overflow-x-auto rounded-md border p-3 font-mono text-xs {pending ? 'opacity-60' : ''}"
            aria-label="The block as it will be written">{preview.after}</pre>
          {@const note = stopNote(model.id, loaded, preview.stops)}
          {#if note}
            <p class="text-muted-foreground mt-2 text-xs">{note}</p>
          {/if}
        {:else if dirty && !pending && !problem && !fieldProblem}
          <p class="text-muted-foreground mt-3 text-xs">That is what the config already says.</p>
        {/if}

        {#if saved}
          <p class="mt-3 text-sm text-emerald-700 dark:text-emerald-400" role="status">{saved}</p>
        {/if}

        <div class="mt-3 flex items-center gap-2">
          <Button size="sm" disabled={!canSave} onclick={save}>{saving ? "Saving…" : "Save"}</Button>
          <Button variant="ghost" size="sm" disabled={!dirty || saving} onclick={reset}>Reset</Button>
        </div>
      {/if}
    </Card.Content>
  </Card.Root>

  <Card.Root class="mt-3 shrink-0 gap-0 overflow-hidden py-0 sm:mt-4">
    <Card.Header class="border-b px-4 py-2">
      <Card.Title class="text-sm font-semibold">Another configuration of this file</Card.Title>
    </Card.Header>
    <Card.Content class="p-3">
      {#if added}
        <p class="text-sm text-emerald-700 dark:text-emerald-400" role="status">
          Added <a class="underline" href="/models/{encodeURIComponent(added.id)}" use:link>{added.id}</a>. Its capacity is
          not measured.
        </p>
      {:else if adding && relativeFile}
        <AddModelPanel
          file={relativeFile}
          initialFrom={model.id}
          {features}
          onclose={() => (adding = false)}
          onadded={(got) => {
            added = got;
            adding = false;
          }}
        />
      {:else}
        <p class="text-muted-foreground text-sm">
          {#if isAudio}
            A second model for the same file can run it with other options, such as another default voice. Each one is
            loaded on its own.
          {:else}
            A second model for the same file can run it with other options, such as the n-gram table on disk instead of
            in RAM, or a different context size. Each one is loaded on its own.
          {/if}
        </p>
        {#if canAdd && relativeFile}
          <Button class="mt-2" variant="secondary" size="sm" onclick={() => (adding = true)}>Add a variant</Button>
        {:else if !canAdd}
          <p class="text-muted-foreground mt-2 text-xs">
            Needs llama-swap started with <code class="font-mono">-models-dir</code> as well as
            <code class="font-mono">-edit-config</code>.
          </p>
        {:else}
          <p class="text-muted-foreground mt-2 text-xs">
            This model's file is not in the models directory ({modelsDir || "unknown"}), so it cannot be added from here.
          </p>
        {/if}
      {/if}
    </Card.Content>
  </Card.Root>

  <Card.Root class="mt-3 shrink-0 gap-0 overflow-hidden py-0 sm:mt-4">
    <Card.Header class="border-b px-4 py-2">
      <Card.Title class="text-sm font-semibold">Remove from the configuration</Card.Title>
    </Card.Header>
    <Card.Content class="p-3">
      <p class="text-muted-foreground text-sm">
        Takes this model's block out of <code class="font-mono">{settings.source}</code>. The model file stays on disk; delete
        it on the Downloads page.
      </p>
      {#if removeProblem}
        <p class="text-destructive mt-2 text-sm">{removeProblem}</p>
      {/if}
      <div class="mt-2 flex items-center gap-2">
        {#if removing === ""}
          <Button variant="outline" size="sm" onclick={askRemove}>Remove model…</Button>
        {:else}
          <span class="text-sm"
            >Remove <code class="font-mono">{model.id}</code> from the config?{removeStops ? " It is loaded, and stops." : ""}</span
          >
          <Button variant="destructive" size="sm" disabled={removing === "busy"} onclick={remove}>
            {removing === "busy" ? "Removing…" : "Remove"}
          </Button>
          <Button variant="ghost" size="sm" disabled={removing === "busy"} onclick={() => (removing = "")}>Keep</Button>
        {/if}
      </div>
    </Card.Content>
  </Card.Root>
{/if}
