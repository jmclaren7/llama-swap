<script lang="ts">
  import { link } from "svelte-spa-router";
  import { Check, ChevronDown, ChevronRight, Copy, Download, Trash2, X } from "@lucide/svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import Tag from "../Tag.svelte";
  import { copyText } from "../../lib/clipboard";
  import { formatRelativeTime } from "../../lib/format";
  import { formatBytes } from "../../lib/downloadsApi";
  import {
    buildName,
    dismissEngineJob,
    engineJobPercent,
    fetchEngineReleases,
    installEngine,
    isEngineJobActive,
    projectPurpose,
    removeEngine,
    useEngine,
    variantState,
    type EngineJob,
    type EngineProject,
    type EngineReleases,
    type EngineVariant,
  } from "../../lib/enginesApi";

  interface Props {
    project: EngineProject;
    dir?: string;
    freeBytes?: number;
    platform?: string;
    /** Whether the builds on offer are shown, and asked for, from the start. */
    open?: boolean;
    /** Called after an action, so the page asks for the state again. */
    onchanged: () => Promise<void>;
  }

  let { project, dir, freeBytes, platform, open = false, onchanged }: Props = $props();

  let showOffers = $state(false);
  let releases = $state<EngineReleases | null>(null);
  let releasesError = $state("");
  let wantNewest = $state(false);
  let showUnfit = $state(false);
  let actionError = $state("");
  let acting = $state(false);
  let confirming = $state("");
  let copied = $state("");

  let release = $derived(wantNewest && releases?.newest ? releases.newest : releases?.stable);
  let fitting = $derived(release?.variants.filter((v) => v.fit !== "no") ?? []);
  let unfit = $derived(release?.variants.filter((v) => v.fit === "no") ?? []);
  let busy = $derived(isEngineJobActive(project.job));
  let name = $derived(project.project);

  function message(cause: unknown): string {
    return cause instanceof Error ? cause.message : String(cause);
  }

  async function loadReleases() {
    releasesError = "";
    try {
      releases = await fetchEngineReleases(name);
    } catch (cause) {
      releasesError = message(cause);
    }
  }

  function toggleOffers() {
    showOffers = !showOffers;
    if (showOffers && !releases) void loadReleases();
  }

  async function act(what: () => Promise<void>) {
    acting = true;
    actionError = "";
    try {
      await what();
      confirming = "";
    } catch (cause) {
      actionError = message(cause);
    } finally {
      acting = false;
      await onchanged();
    }
  }

  async function copy(path: string) {
    if (await copyText(path)) {
      copied = path;
      setTimeout(() => {
        if (copied === path) copied = "";
      }, 1500);
    }
  }

  // Opened from the start only once, so a refresh does not reopen it.
  let opened = false;
  $effect(() => {
    if (open && !opened && !project.reason) {
      opened = true;
      showOffers = true;
      void loadReleases();
    }
  });

  const jobText: Record<EngineJob["state"], string> = {
    downloading: "Downloading",
    unpacking: "Unpacking",
    testing: "Trying it out",
    done: "Installed",
    failed: "Failed",
    cancelled: "Cancelled",
  };

  const installLabel = { new: "Install", update: "Update", older: "Install", installed: "" };

  const nextStep: Record<string, string> = {
    text: "Get a model on the",
    images: "Get an image model on the",
    speech: "Get a speech model on the",
  };
</script>

{#snippet variantRows(variants: EngineVariant[])}
  <ul class="divide-y">
    {#each variants as v (v.variant)}
      {@const state = release ? variantState(project, v.variant, release.build) : "new"}
      <li class="flex flex-wrap items-center gap-x-4 gap-y-1 py-2.5">
        <div class="min-w-0 flex-1 basis-64">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-sm font-medium">{v.label}</span>
            {#if v.fit === "best"}
              <Tag>Recommended</Tag>
            {/if}
          </div>
          <p class="mt-0.5 text-xs text-muted-foreground">{v.note}</p>
        </div>
        <span class="w-20 text-right text-sm tabular-nums">{formatBytes(v.size)}</span>
        <div class="flex w-28 justify-end">
          {#if state === "installed"}
            <span class="flex items-center gap-1 text-sm text-muted-foreground"><Check class="size-4" /> Installed</span>
          {:else}
            <Button
              variant={v.fit === "best" ? "default" : "secondary"}
              size="sm"
              disabled={busy || acting || v.fit === "no"}
              onclick={() => release && act(() => installEngine(name, v.variant, release.build))}
            >
              <Download />
              {installLabel[state]}
            </Button>
          {/if}
        </div>
      </li>
    {/each}
  </ul>
{/snippet}

<section class="mb-4 rounded-lg border p-4" aria-label={name}>
  <div class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
    <h4 class="font-semibold">{name}</h4>
    <span class="text-xs text-muted-foreground">
      {projectPurpose[name] ?? ""} Models start <code class="font-mono">{project.server}</code>.
    </span>
  </div>

  {#if actionError}
    <p class="mt-2 text-sm text-destructive" role="alert">{actionError}</p>
  {/if}

  {#if project.job}
    {@const job = project.job}
    {@const percent = engineJobPercent(job)}
    <div class="mt-3 rounded-md border p-3">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span class="min-w-0 flex-1 text-sm">{name} {buildName(job)}, {job.label}</span>
        <span class="text-sm">{jobText[job.state]}{job.state === "downloading" ? ` ${percent}%` : ""}</span>
        <Button variant="ghost" size="sm" onclick={() => act(() => dismissEngineJob(name))}>
          <X />
          {busy ? "Cancel" : "Dismiss"}
        </Button>
      </div>
      <div
        class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted"
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-label="Install progress of {name}"
      >
        <div
          class="h-full rounded-full transition-[width] {job.state === 'done' ? 'bg-green-500' : job.state === 'failed' ? 'bg-destructive' : 'bg-primary'}"
          style="width: {percent}%"
        ></div>
      </div>
      <p class="mt-1 text-xs break-words {job.state === 'failed' ? 'text-destructive' : 'text-muted-foreground'}">
        {#if job.state === "failed"}
          {job.error}
        {:else if job.state === "done"}
          It runs on this machine and is in use now. {nextStep[project.for] ?? nextStep.text}
          <a class="underline" href="/downloads" use:link>Downloads</a> page.
        {:else}
          {formatBytes(job.bytes_done)} of {formatBytes(job.bytes_total)}
        {/if}
      </p>
    </div>
  {/if}

  {#if project.installed.length > 0}
    <ul class="mt-3 space-y-5">
      {#each project.installed as engine (engine.variant)}
        {@const current = engine.builds.find((b) => b.current)}
        <li>
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span class="text-sm font-medium">{engine.label}</span>
            {#if current?.devices?.length}
              <span class="text-xs text-muted-foreground">on {current.devices.join(", ")}</span>
            {/if}
            <span class="text-xs text-muted-foreground">
              {engine.used_by.length > 0 ? `Used by ${engine.used_by.join(", ")}` : "No model uses it yet"}
            </span>
          </div>
          <div class="mt-1 flex items-center gap-1">
            <code class="min-w-0 font-mono text-xs break-all text-muted-foreground">{engine.server}</code>
            <Button variant="ghost" size="sm" title="Copy the path for a model's cmd" onclick={() => copy(engine.server)}>
              {#if copied === engine.server}<Check /> Copied{:else}<Copy /> Path{/if}
            </Button>
          </div>
          <ul class="mt-1 divide-y">
            {#each engine.builds as build (build.build)}
              {@const key = `${engine.variant}/${build.build}`}
              <li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5">
                <span class="min-w-0 flex-1 font-mono text-sm">{buildName(build)}</span>
                {#if build.installed && !build.installed.startsWith("0001")}
                  <span class="text-xs text-muted-foreground" title={build.installed}>installed {formatRelativeTime(build.installed)}</span>
                {/if}
                {#if build.current}
                  <Tag>In use</Tag>
                {:else}
                  <Button variant="secondary" size="sm" disabled={busy || acting} onclick={() => act(() => useEngine(name, engine.variant, build.build))}>
                    Use this one
                  </Button>
                {/if}
                {#if !build.current || engine.builds.length === 1}
                  {#if confirming === key}
                    <Button variant="destructive" size="sm" disabled={busy || acting} onclick={() => act(() => removeEngine(name, engine.variant, build.build))}>
                      Remove
                    </Button>
                    <Button variant="ghost" size="sm" onclick={() => (confirming = "")}>Keep</Button>
                  {:else}
                    <Button variant="ghost" size="sm" aria-label="Remove {buildName(build)}" onclick={() => (confirming = key)}><Trash2 /></Button>
                  {/if}
                {/if}
              </li>
            {/each}
          </ul>
        </li>
      {/each}
    </ul>
    <p class="mt-3 text-xs text-muted-foreground">Models that are loaded keep the build they started with until they are unloaded.</p>
  {/if}

  {#if project.reason}
    <p class="mt-3 text-sm text-muted-foreground">{project.reason}</p>
  {:else}
    <button
      type="button"
      class="mt-3 flex items-center gap-1 text-sm font-medium text-muted-foreground hover:text-foreground"
      aria-expanded={showOffers}
      onclick={toggleOffers}
    >
      {#if showOffers}<ChevronDown class="size-4" />{:else}<ChevronRight class="size-4" />{/if}
      Get {name}
    </button>
    {#if showOffers}
      <div class="mt-2">
        <p class="mb-2 text-xs text-muted-foreground">
          Installing to <code class="font-mono">{dir}</code>{#if freeBytes !== undefined}, {formatBytes(freeBytes)} free{/if}
        </p>
        {#if releasesError}
          <p class="text-sm text-destructive">{releasesError}</p>
          <Button class="mt-2" variant="secondary" size="sm" onclick={loadReleases}>Try again</Button>
        {:else if !releases || !release}
          <p class="text-sm text-muted-foreground">Asking GitHub for the builds…</p>
        {:else}
          <div class="mb-1 flex flex-wrap items-center gap-2" role="group" aria-label="Which build of {name}">
            <Button variant={wantNewest ? "ghost" : "secondary"} size="sm" aria-pressed={!wantNewest} onclick={() => (wantNewest = false)}>
              {releases.stable.version ? "Stable" : "Latest"}: {buildName(releases.stable)}
            </Button>
            {#if releases.newest}
              <Button variant={wantNewest ? "secondary" : "ghost"} size="sm" aria-pressed={wantNewest} onclick={() => (wantNewest = true)}>
                Newest: {buildName(releases.newest)}
              </Button>
            {/if}
            <span class="text-xs text-muted-foreground" title={release.published}>from {formatRelativeTime(release.published)}</span>
          </div>
          {#if wantNewest}
            <p class="text-xs text-muted-foreground">
              Take this one when you need a model or a fix that the stable release does not have.
            </p>
          {/if}

          {#if fitting.length === 0 && unfit.length === 0}
            <p class="mt-2 text-sm text-muted-foreground">{name} has no build for {platform}.</p>
          {:else}
            {@render variantRows(fitting)}
          {/if}
          {#if unfit.length > 0}
            <button
              type="button"
              class="mt-2 text-xs text-muted-foreground underline-offset-4 hover:underline"
              onclick={() => (showUnfit = !showUnfit)}
            >
              {showUnfit ? "Hide" : "Show"} the {unfit.length} that cannot run on this machine
            </button>
            {#if showUnfit}
              {@render variantRows(unfit)}
            {/if}
          {/if}
          <p class="mt-3 text-xs text-muted-foreground">
            From the <a class="underline" href="https://github.com/{project.repo}/releases" target="_blank" rel="noreferrer">{name} project</a>.
            Each file is checked against the checksum GitHub lists, and a GPU build has to find your GPU before it is used.
          </p>
        {/if}
      </div>
    {/if}
  {/if}
</section>
