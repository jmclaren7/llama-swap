<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import EngineProjectCard from "../components/engines/EngineProjectCard.svelte";
  import { fetchEngines, isEngineJobActive, type EnginesStatus } from "../lib/enginesApi";

  let status = $state<EnginesStatus | null>(null);
  let loadError = $state("");

  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  async function poll() {
    try {
      status = await fetchEngines();
      loadError = "";
    } catch (cause) {
      loadError = cause instanceof Error ? cause.message : String(cause);
    }
    if (stopped) return;
    clearTimeout(timer);
    const active = status?.projects.some((p) => isEngineJobActive(p.job)) ?? false;
    timer = setTimeout(poll, active ? 700 : 15000);
  }

  onMount(poll);
  onDestroy(() => {
    stopped = true;
    clearTimeout(timer);
  });
</script>

<div class="p-2">
  <div class="mt-4 mb-4">
    <h3 class="text-lg font-semibold">Engines</h3>
    <p class="text-sm text-muted-foreground">
      The programs that run your models. llama-swap can install them, keep them up to date, and go back to the build before.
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
    {#each status.projects as project, i (project.project)}
      <EngineProjectCard
        {project}
        dir={status.dir}
        freeBytes={status.free_bytes}
        platform={status.platform}
        open={i === 0}
        onchanged={poll}
      />
    {/each}
  {/if}
</div>
