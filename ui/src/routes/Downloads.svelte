<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { link } from "svelte-spa-router";
  import { Check, Copy, Download, ExternalLink, Plus, Search, Trash2, X } from "@lucide/svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import Tag from "../components/Tag.svelte";
  import AddModelPanel from "../components/downloads/AddModelPanel.svelte";
  import ModelBadges from "../components/model/ModelBadges.svelte";
  import { fileBadges } from "../lib/capabilities";
  import { copyText } from "../lib/clipboard";
  import { formatRelativeTime } from "../lib/format";
  import {
    absolutePath,
    canAddFile,
    deleteFile,
    fetchDownloads,
    formatBytes,
    groupStatus,
    isActive,
    jobPercent,
    jobSummary,
    lookupRepo,
    removeJob,
    startDownload,
    type DownloadJob,
    type DownloadsStatus,
    type LocalFile,
    type ModelDraft,
    type RepoGroup,
    type RepoListing,
  } from "../lib/downloadsApi";

  let status = $state<DownloadsStatus | null>(null);
  let loadError = $state("");

  let spec = $state("");
  let subdir = $state("");
  let listing = $state<RepoListing | null>(null);
  let lookingUp = $state(false);
  let lookupError = $state("");
  let showOther = $state(false);
  let startError = $state("");
  let starting = $state("");

  let confirming = $state("");
  let fileError = $state("");
  let copiedPath = $state("");
  let adding = $state("");
  let added = $state<ModelDraft | null>(null);

  let models = $derived(listing?.groups.filter((g) => g.kind === "model") ?? []);
  let projectors = $derived(listing?.groups.filter((g) => g.kind === "projector") ?? []);
  let others = $derived(listing?.groups.filter((g) => g.kind === "other") ?? []);
  // Newest first: the job the user just started is the one they look for.
  let jobs = $derived([...(status?.jobs ?? [])].reverse());
  let addable = $derived(status?.files.some((f) => canAddFile(f) && f.used_by.length === 0) ?? false);

  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  async function refresh() {
    try {
      status = await fetchDownloads();
      loadError = "";
    } catch (cause) {
      loadError = cause instanceof Error ? cause.message : "Downloads unavailable";
    }
  }

  // Progress is polled: once a second while something is downloading, and
  // slowly otherwise so files added outside llama-swap still show up.
  async function poll() {
    await refresh();
    if (stopped) return;
    const busy = status?.jobs.some(isActive) ?? false;
    timer = setTimeout(poll, busy ? 1000 : 15000);
  }

  function pollNow() {
    clearTimeout(timer);
    void poll();
  }

  onMount(poll);
  onDestroy(() => {
    stopped = true;
    clearTimeout(timer);
  });

  async function lookUp() {
    const wanted = spec.trim();
    if (wanted === "") return;
    lookingUp = true;
    lookupError = "";
    startError = "";
    try {
      listing = await lookupRepo(wanted);
      showOther = false;
    } catch (cause) {
      listing = null;
      lookupError = cause instanceof Error ? cause.message : String(cause);
    } finally {
      lookingUp = false;
    }
  }

  async function download(group: RepoGroup) {
    if (!listing) return;
    starting = group.name;
    startError = "";
    try {
      await startDownload(listing.repo, listing.commit, group.files, subdir);
      pollNow();
    } catch (cause) {
      startError = cause instanceof Error ? cause.message : String(cause);
    } finally {
      starting = "";
    }
  }

  async function dismiss(job: DownloadJob) {
    try {
      await removeJob(job.id);
    } catch {
      // Already gone; the refresh below shows the current list.
    }
    pollNow();
  }

  async function remove(file: LocalFile) {
    fileError = "";
    try {
      await deleteFile(file.path, file.used_by.length > 0);
      confirming = "";
      pollNow();
    } catch (cause) {
      fileError = cause instanceof Error ? cause.message : String(cause);
    }
  }

  // The config is reloaded a moment after it is written, and only then does
  // the file show as used, so the list is read again once that has happened.
  function modelAdded(model: ModelDraft) {
    added = model;
    adding = "";
    pollNow();
    setTimeout(() => {
      if (!stopped) pollNow();
    }, 2500);
  }

  async function copy(path: string) {
    if (await copyText(path)) {
      copiedPath = path;
      setTimeout(() => {
        if (copiedPath === path) copiedPath = "";
      }, 1500);
    }
  }

  const barClass: Record<DownloadJob["state"], string> = {
    queued: "bg-muted-foreground/40",
    downloading: "bg-primary",
    verifying: "bg-primary/60",
    done: "bg-green-500",
    failed: "bg-destructive",
    cancelled: "bg-muted-foreground/40",
  };

  const stateLabel: Record<DownloadJob["state"], string> = {
    queued: "Queued",
    downloading: "Downloading",
    verifying: "Checking",
    done: "Done",
    failed: "Failed",
    cancelled: "Cancelled",
  };
</script>

{#snippet groupRows(groups: RepoGroup[])}
  <ul class="divide-y">
    {#each groups as group (group.name)}
      {@const state = status ? groupStatus(group, subdir, status) : "available"}
      <li class="flex flex-wrap items-center gap-x-4 gap-y-1 py-2">
        <code class="min-w-0 flex-1 font-mono text-sm break-all">{group.name}</code>
        {#if group.quant}
          <Tag class="font-mono">{group.quant}</Tag>
        {/if}
        {#if group.files.length > 1}
          <span class="text-xs text-muted-foreground">{group.files.length} parts</span>
        {/if}
        <span class="w-20 text-right text-sm tabular-nums">{formatBytes(group.size)}</span>
        <div class="flex w-32 justify-end">
          {#if state === "downloaded"}
            <span class="flex items-center gap-1 text-sm text-muted-foreground"><Check class="size-4" /> Downloaded</span>
          {:else if state === "active"}
            <span class="text-sm text-muted-foreground">In the queue</span>
          {:else}
            <Button variant="secondary" size="sm" onclick={() => download(group)} disabled={starting !== ""}>
              <Download />
              {starting === group.name ? "Starting…" : "Download"}
            </Button>
          {/if}
        </div>
      </li>
    {/each}
  </ul>
{/snippet}

<div class="p-2">
  <div class="mt-4 mb-4">
    <h3 class="text-lg font-semibold">Downloads</h3>
    <p class="text-sm text-muted-foreground">Fetch model files from Hugging Face onto this server, and manage the ones already here.</p>
  </div>

  {#if !status && !loadError}
    <div class="rounded-lg border p-6 text-sm text-muted-foreground">Loading…</div>
  {:else if !status}
    <div class="rounded-lg border border-destructive/50 p-6">
      <h4 class="font-semibold">Downloads unavailable</h4>
      <p class="mt-1 text-sm text-muted-foreground">{loadError}</p>
    </div>
  {:else if !status.enabled}
    <div class="rounded-lg border p-6">
      <h4 class="font-semibold">Downloads are off</h4>
      <p class="mt-1 text-sm text-muted-foreground">
        llama-swap only writes model files where it is told to. Start it with
        <code class="font-mono">-models-dir</code> and the directory your models live in.
      </p>
    </div>
  {:else}
    {#if loadError}
      <p class="mb-3 text-sm text-destructive">Refresh failed: {loadError}</p>
    {/if}

    <section class="rounded-lg border p-4">
      <div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h4 class="text-sm font-semibold text-muted-foreground">Hugging Face</h4>
        <span class="text-xs text-muted-foreground">
          Saving to <code class="font-mono">{status.dir}</code>{#if status.free_bytes !== undefined}, {formatBytes(status.free_bytes)} free{/if}
        </span>
      </div>

      <form
        class="flex flex-wrap items-start gap-2"
        onsubmit={(e) => {
          e.preventDefault();
          void lookUp();
        }}
      >
        <Input
          type="text"
          class="h-8 min-w-[16rem] flex-1 font-mono text-sm"
          placeholder="owner/repo, owner/repo:QUANT or a huggingface.co link"
          aria-label="Hugging Face repository"
          bind:value={spec}
          disabled={lookingUp}
        />
        <Input
          type="text"
          class="h-8 w-44 font-mono text-sm"
          placeholder="Folder (optional)"
          aria-label="Folder inside the models directory"
          title="A folder inside the models directory. Use one to keep files with the same name apart."
          bind:value={subdir}
        />
        <Button type="submit" size="sm" class="h-8" disabled={lookingUp || spec.trim() === ""}>
          <Search />
          {lookingUp ? "Looking…" : "List files"}
        </Button>
      </form>

      {#if lookupError}
        <p class="mt-3 text-sm text-destructive">{lookupError}</p>
      {/if}

      {#if listing}
        <div class="mt-4 flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm">
          <a
            class="flex items-center gap-1 font-mono underline-offset-4 hover:underline"
            href="https://huggingface.co/{listing.repo}"
            target="_blank"
            rel="noreferrer"
          >
            {listing.repo}
            <ExternalLink class="size-3.5" />
          </a>
          <span class="text-xs text-muted-foreground" title={listing.commit}>at commit {listing.commit.slice(0, 7)}</span>
        </div>

        {#if listing.gated}
          <p class="mt-2 rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm">
            {#if status.has_token}
              This model is gated. The download works once the account behind llama-swap's token has accepted its terms on Hugging
              Face.
            {:else}
              This model is gated and llama-swap has no Hugging Face token, so the download will be refused. Accept the model's
              terms on Hugging Face, then start llama-swap with <code class="font-mono">HF_TOKEN</code> set.
            {/if}
          </p>
        {/if}

        {#if startError}
          <p class="mt-3 text-sm text-destructive">{startError}</p>
        {/if}

        {#if models.length === 0 && projectors.length === 0}
          <p class="mt-3 text-sm text-muted-foreground">
            {listing.quant ? `No GGUF file here matches ${listing.quant}.` : "This repository has no GGUF model files."}
          </p>
        {:else}
          <div class="mt-2">
            {@render groupRows(models)}
          </div>
        {/if}

        {#if projectors.length > 0}
          <h5 class="mt-4 text-xs font-semibold text-muted-foreground">Projectors</h5>
          {@render groupRows(projectors)}
        {/if}

        {#if others.length > 0}
          <button
            type="button"
            class="mt-3 text-xs text-muted-foreground underline-offset-4 hover:underline"
            onclick={() => (showOther = !showOther)}
          >
            {showOther ? "Hide" : "Show"} the {others.length} other {others.length === 1 ? "file" : "files"}
          </button>
          {#if showOther}
            {@render groupRows(others)}
          {/if}
        {/if}
      {/if}
    </section>

    {#if jobs.length > 0}
      <section class="mt-4 rounded-lg border p-4">
        <h4 class="mb-3 text-sm font-semibold text-muted-foreground">Activity</h4>
        <ul class="space-y-4">
          {#each jobs as job (job.id)}
            {@const percent = jobPercent(job)}
            <li>
              <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                <code class="min-w-0 flex-1 font-mono text-sm break-all">{job.name}</code>
                <span class="text-xs text-muted-foreground">{job.repo}</span>
                <span class="w-24 text-right text-sm">{stateLabel[job.state]}{isActive(job) ? ` ${percent}%` : ""}</span>
                {#if isActive(job)}
                  <Button variant="ghost" size="sm" onclick={() => dismiss(job)}><X /> Cancel</Button>
                {:else}
                  <Button variant="ghost" size="sm" onclick={() => dismiss(job)} title="Remove from this list"><X /> Dismiss</Button>
                {/if}
              </div>
              <div
                class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted"
                role="progressbar"
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={percent}
                aria-label="Download progress of {job.name}"
              >
                <div class="h-full rounded-full transition-[width] {barClass[job.state]}" style="width: {percent}%"></div>
              </div>
              <p class="mt-1 text-xs {job.state === 'failed' ? 'text-destructive' : 'text-muted-foreground'}">{jobSummary(job)}</p>
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    <section class="mt-4 rounded-lg border p-4">
      <div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h4 class="text-sm font-semibold text-muted-foreground">Files on this server</h4>
        <span class="text-xs text-muted-foreground">{status.files.length} in <code class="font-mono">{status.dir}</code></span>
      </div>

      {#if status.files.length === 0}
        <p class="text-sm text-muted-foreground">Nothing here yet.</p>
      {:else}
        <p class="mb-2 text-sm text-muted-foreground">
          A file is served once a model in the configuration names it in its <code class="font-mono">cmd</code>.
        </p>
        {#if addable && !status.can_add}
          <p class="mb-2 text-sm text-muted-foreground">
            To add one to the configuration from here, start llama-swap with <code class="font-mono">-edit-config</code> as well.
          </p>
        {/if}
        {#if added}
          <div class="mb-2 flex flex-wrap items-start gap-x-3 gap-y-1 rounded-md border border-green-500/50 bg-green-500/10 p-3 text-sm">
            <p class="min-w-0 flex-1">
              Added
              <a class="font-mono underline underline-offset-4" href="/models/{encodeURIComponent(added.id)}" use:link>{added.id}</a>
              to <code class="font-mono break-all">{added.source}</code>.
              {#if added.capacities.length > 0}
                Its capacity is not measured: load it once and compare what it takes with what is declared.
              {/if}
            </p>
            <Button variant="ghost" size="sm" onclick={() => (added = null)} aria-label="Dismiss"><X /></Button>
          </div>
        {/if}
        {#if fileError}
          <p class="mb-2 text-sm text-destructive">{fileError}</p>
        {/if}
        <ul class="divide-y">
          {#each status.files as file (file.path)}
            {@const full = absolutePath(status.dir ?? "", file.path)}
            <li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
              <div class="min-w-0 flex-1">
                <code class="font-mono text-sm break-all">{file.path}</code>
                <ModelBadges badges={fileBadges(file.info)} class="mt-1" />
                <div class="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                  {#if file.partial}
                    <Tag>{file.busy ? "downloading" : "unfinished download"}</Tag>
                  {/if}
                  {#if file.link}
                    <span title="A link to a file stored elsewhere. Deleting it leaves that file in place."><Tag>link</Tag></span>
                  {/if}
                  {#if file.used_by.length > 0}
                    <span>Used by {file.used_by.join(", ")}</span>
                  {:else if file.info?.kind === "projector"}
                    <span>
                      Not loaded by a model. Choose it on a model's Settings tab to give that model
                      {file.info.audio && !file.info.vision ? "audio" : "image"} input.
                    </span>
                  {:else if !file.partial}
                    <span>Not in the configuration</span>
                  {/if}
                </div>
              </div>
              <span class="hidden text-xs text-muted-foreground sm:inline" title={file.modified}>{formatRelativeTime(file.modified)}</span>
              <span class="w-20 text-right text-sm tabular-nums">{formatBytes(file.size)}</span>
              {#if confirming === file.path}
                <span class="flex items-center gap-1 text-sm">
                  {file.used_by.length > 0 ? "A model uses it. Delete anyway?" : "Delete it?"}
                  <Button variant="destructive" size="sm" onclick={() => remove(file)}>Delete</Button>
                  <Button variant="ghost" size="sm" onclick={() => (confirming = "")}>Keep</Button>
                </span>
              {:else}
                {#if status.can_add && canAddFile(file) && adding !== file.path}
                  <Button
                    variant={file.used_by.length > 0 ? "ghost" : "secondary"}
                    size="sm"
                    title={file.used_by.length > 0
                      ? "Add another model that loads this file, with its own options"
                      : "Add a model that loads this file"}
                    onclick={() => {
                      adding = file.path;
                      added = null;
                    }}
                  >
                    <Plus /> {file.used_by.length > 0 ? "Add another config" : "Add to config"}
                  </Button>
                {/if}
                <Button variant="ghost" size="sm" onclick={() => copy(full)} title="Copy {full}">
                  {#if copiedPath === full}
                    <Check /> Copied
                  {:else}
                    <Copy /> Path
                  {/if}
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={file.busy}
                  title={file.busy ? "Cancel the download first" : `Delete ${file.path}`}
                  aria-label="Delete {file.path}"
                  onclick={() => {
                    confirming = file.path;
                    fileError = "";
                  }}
                >
                  <Trash2 />
                </Button>
              {/if}
              {#if adding === file.path}
                <AddModelPanel
                  file={file.path}
                  initialFrom={file.used_by[0]}
                  features={(file.info?.features ?? []).map((f) => f.key)}
                  onclose={() => (adding = "")}
                  onadded={modelAdded}
                />
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {/if}
</div>
