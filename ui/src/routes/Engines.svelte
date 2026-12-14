<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { link } from "svelte-spa-router";
  import { Check, Copy, Download, Trash2, X } from "@lucide/svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import Tag from "../components/Tag.svelte";
  import { copyText } from "../lib/clipboard";
  import { formatRelativeTime } from "../lib/format";
  import { formatBytes } from "../lib/downloadsApi";
  import {
    buildName,
    dismissEngineJob,
    engineJobPercent,
    fetchEngineReleases,
    fetchEngines,
    installEngine,
    isEngineJobActive,
    removeEngine,
    useEngine,
    variantState,
    type EngineJob,
    type EngineReleases,
    type EnginesStatus,
    type EngineVariant,
  } from "../lib/enginesApi";

  let status = $state<EnginesStatus | null>(null);
  let loadError = $state("");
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
  let busy = $derived(isEngineJobActive(status?.job));

  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  async function poll() {
    try {
      status = await fetchEngines();
      loadError = "";
    } catch (cause) {
      loadError = message(cause);
    }
    if (stopped) return;
    clearTimeout(timer);
    timer = setTimeout(poll, isEngineJobActive(status?.job) ? 700 : 15000);
  }

  function message(cause: unknown): string {
    return cause instanceof Error ? cause.message : String(cause);
  }

  async function loadReleases() {
    releasesError = "";
    try {
      releases = await fetchEngineReleases();
    } catch (cause) {
      releasesError = message(cause);
    }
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
      await poll();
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

  onMount(async () => {
    await poll();
    if (status?.enabled) await loadReleases();
  });
  onDestroy(() => {
    stopped = true;
    clearTimeout(timer);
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
</script>

{#snippet variantRows(variants: EngineVariant[])}
  <ul class="divide-y">
    {#each variants as v (v.variant)}
      {@const state = status && release ? variantState(status, v.variant, release.build) : "new"}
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
              onclick={() => release && act(() => installEngine(v.variant, release.build))}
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

<div class="p-2">
  <div class="mt-4 mb-4">
    <h3 class="text-lg font-semibold">Engines</h3>
    <p class="text-sm text-muted-foreground">
      The programs that run your models. llama-swap can install llama.cpp, keep it up to date, and go back to the build before.
    </p>
  </div>

  {#if !status && !loadError}
    <div class="rounded-lg border p-6 text-sm text-muted-foreground">Loading…</div>
  {:else if !status}
    <div class="rounded-lg border border-destructive/50 p-6">
      <h4 class="font-semibold">Engines unavailable</h4>
      <p class="mt-1 text-sm text-muted-foreground">{loadError}</p>
    </div>
  {:else if !status.enabled}
    <div class="rounded-lg border p-6">
      <h4 class="font-semibold">Installing engines is off</h4>
      <p class="mt-1 text-sm text-muted-foreground">
        {#if status.dir}
          {status.reason}
        {:else}
          llama-swap only installs programs where it is told to. Start it with
          <code class="font-mono">-engines-dir</code> and a directory for them.
        {/if}
      </p>
    </div>
  {:else}
    {#if loadError}
      <p class="mb-3 text-sm text-destructive">Refresh failed: {loadError}</p>
    {/if}
    {#if actionError}
      <p class="mb-3 text-sm text-destructive" role="alert">{actionError}</p>
    {/if}

    {#if status.job}
      {@const job = status.job}
      {@const percent = engineJobPercent(job)}
      <section class="mb-4 rounded-lg border p-4">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span class="min-w-0 flex-1 text-sm">llama.cpp {buildName(job)}, {job.label}</span>
          <span class="text-sm">{jobText[job.state]}{job.state === "downloading" ? ` ${percent}%` : ""}</span>
          <Button variant="ghost" size="sm" onclick={() => act(dismissEngineJob)}>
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
          aria-label="Install progress"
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
            It runs on this machine and is in use now. Get a model on the <a class="underline" href="/downloads" use:link>Downloads</a> page.
          {:else}
            {formatBytes(job.bytes_done)} of {formatBytes(job.bytes_total)}
          {/if}
        </p>
      </section>
    {/if}

    {#if status.installed.length > 0}
      <section class="mb-4 rounded-lg border p-4">
        <h4 class="mb-3 text-sm font-semibold text-muted-foreground">Installed</h4>
        <ul class="space-y-5">
          {#each status.installed as engine (engine.variant)}
            {@const current = engine.builds.find((b) => b.current)}
            <li>
              <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span class="text-sm font-medium">llama.cpp, {engine.label}</span>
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
                      <Button variant="secondary" size="sm" disabled={busy || acting} onclick={() => act(() => useEngine(engine.variant, build.build))}>
                        Use this one
                      </Button>
                    {/if}
                    {#if !build.current || engine.builds.length === 1}
                      {#if confirming === key}
                        <Button variant="destructive" size="sm" disabled={busy || acting} onclick={() => act(() => removeEngine(engine.variant, build.build))}>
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
        <p class="mt-3 text-xs text-muted-foreground">
          Models that are loaded keep the build they started with until they are unloaded.
        </p>
      </section>
    {/if}

    <section class="rounded-lg border p-4">
      <div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h4 class="text-sm font-semibold text-muted-foreground">Get llama.cpp</h4>
        <span class="text-xs text-muted-foreground">
          Installing to <code class="font-mono">{status.dir}</code>{#if status.free_bytes !== undefined}, {formatBytes(status.free_bytes)} free{/if}
        </span>
      </div>

      {#if releasesError}
        <p class="text-sm text-destructive">{releasesError}</p>
        <Button class="mt-2" variant="secondary" size="sm" onclick={loadReleases}>Try again</Button>
      {:else if !releases || !release}
        <p class="text-sm text-muted-foreground">Asking GitHub for the builds…</p>
      {:else}
        <div class="mb-1 flex flex-wrap items-center gap-2" role="group" aria-label="Which build">
          <Button variant={wantNewest ? "ghost" : "secondary"} size="sm" aria-pressed={!wantNewest} onclick={() => (wantNewest = false)}>
            Stable: {buildName(releases.stable)}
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
            Several of these come out each day. Take one when you need a model or a fix that the stable release does not have.
          </p>
        {/if}

        {#if fitting.length === 0 && unfit.length === 0}
          <p class="mt-2 text-sm text-muted-foreground">llama.cpp has no build for {status.platform}.</p>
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
          From the <a class="underline" href="https://github.com/ggml-org/llama.cpp/releases" target="_blank" rel="noreferrer">llama.cpp project</a>.
          Each file is checked against the checksum GitHub lists, and the build has to find your GPU before it is used.
        </p>
      {/if}
    </section>
  {/if}
</div>
