<script lang="ts">
  import { onMount } from "svelte";
  import { Check, Copy, RefreshCw } from "@lucide/svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import { copyText } from "../lib/clipboard";
  import {
    addressLabel,
    fetchNetwork,
    keyExpiryNotice,
    openAIBaseUrl,
    tailscaleSummary,
    type NetworkInfo,
    type Tone,
  } from "../lib/networkApi";

  let info = $state<NetworkInfo | null>(null);
  let loading = $state(true);
  let error = $state("");
  let copiedUrl = $state("");

  let summary = $derived(info ? tailscaleSummary(info.tailscale) : null);
  let expiry = $derived(info ? keyExpiryNotice(info.tailscale.key_expiry, new Date()) : null);
  let onUnixSocket = $derived(info?.listen.startsWith("unix://") ?? false);

  const toneClass: Record<Tone, string> = {
    ok: "bg-green-500",
    warn: "bg-amber-500",
    off: "bg-muted-foreground/40",
  };

  async function load() {
    loading = true;
    try {
      info = await fetchNetwork();
      error = "";
    } catch (cause) {
      error = cause instanceof Error ? cause.message : "Network information unavailable";
    } finally {
      loading = false;
    }
  }

  async function copy(url: string) {
    if (await copyText(url)) {
      copiedUrl = url;
      setTimeout(() => {
        if (copiedUrl === url) copiedUrl = "";
      }, 1500);
    }
  }

  onMount(load);
</script>

<div class="p-2">
  <div class="mt-4 mb-4 flex items-start justify-between gap-4">
    <div>
      <h3 class="text-lg font-semibold">Network</h3>
      <p class="text-sm text-muted-foreground">Where this server can be reached, and the state of Tailscale on it.</p>
    </div>
    <Button variant="outline" size="sm" onclick={load} disabled={loading} title="Refresh">
      <RefreshCw class={loading ? "animate-spin" : ""} /> Refresh
    </Button>
  </div>

  {#if !info && loading}
    <div class="rounded-lg border p-6 text-sm text-muted-foreground">Loading network information…</div>
  {:else if !info}
    <div class="rounded-lg border border-destructive/50 p-6">
      <h4 class="font-semibold">Network information unavailable</h4>
      <p class="mt-1 text-sm text-muted-foreground">{error}</p>
    </div>
  {:else}
    {#if error}
      <p class="mb-3 text-sm text-destructive">Refresh failed: {error}</p>
    {/if}

    <section class="rounded-lg border p-4">
      <div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h4 class="text-sm font-semibold text-muted-foreground">Addresses</h4>
        <span class="text-xs text-muted-foreground">
          Listening on <code class="font-mono">{info.listen}</code>{info.tls ? " with TLS" : ""}
        </span>
      </div>

      {#if onUnixSocket}
        <p class="text-sm text-muted-foreground">llama-swap is listening on a Unix socket, which has no URL.</p>
      {:else if info.addresses.length === 0}
        <p class="text-sm text-muted-foreground">No address was found for this listener.</p>
      {:else}
        <p class="mb-3 text-sm text-muted-foreground">
          Base URLs for OpenAI-compatible clients. llama-swap accepts connections on each of these; a firewall can still block one.
        </p>
        <ul class="divide-y">
          {#each info.addresses as address (address.url)}
            {@const base = openAIBaseUrl(address)}
            <li class="flex flex-wrap items-center gap-x-4 gap-y-1 py-2">
              <div class="w-44 shrink-0 text-sm">
                {addressLabel(address)}
                {#if address.interface}
                  <span class="text-xs text-muted-foreground">({address.interface})</span>
                {/if}
              </div>
              <code class="min-w-0 flex-1 font-mono text-sm break-all">{base}</code>
              <Button variant="ghost" size="sm" onclick={() => copy(base)} title="Copy {base}">
                {#if copiedUrl === base}
                  <Check /> Copied
                {:else}
                  <Copy /> Copy
                {/if}
              </Button>
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    <section class="mt-4 rounded-lg border p-4">
      <div class="mb-3 flex items-center justify-between gap-4">
        <h4 class="text-sm font-semibold text-muted-foreground">Tailscale</h4>
        {#if summary}
          <span class="flex items-center gap-2 text-sm">
            <span class="size-2 rounded-full {toneClass[summary.tone]}" aria-hidden="true"></span>
            {summary.text}
          </span>
        {/if}
      </div>

      {#if !info.tailscale.installed}
        <p class="text-sm text-muted-foreground">The <code class="font-mono">tailscale</code> command was not found on this host.</p>
      {:else if info.tailscale.error}
        <p class="text-sm text-muted-foreground">
          <code class="font-mono">tailscale status</code> failed: {info.tailscale.error}
        </p>
      {:else}
        {#if info.tailscale.health.length > 0}
          <ul class="mb-3 space-y-1 rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm">
            {#each info.tailscale.health as warning (warning)}
              <li>{warning}</li>
            {/each}
          </ul>
        {/if}
        <dl class="grid grid-cols-[minmax(8rem,auto)_1fr] gap-x-4 gap-y-2 text-sm">
          <dt class="text-muted-foreground">Device</dt><dd>{info.tailscale.hostname || "Not reported"}</dd>
          <dt class="text-muted-foreground">Name</dt>
          <dd class="font-mono break-all">{info.tailscale.dns_name || "Not reported"}</dd>
          <dt class="text-muted-foreground">Addresses</dt>
          <dd class="font-mono break-all">{info.tailscale.ips.length > 0 ? info.tailscale.ips.join(", ") : "None"}</dd>
          <dt class="text-muted-foreground">Key</dt>
          <dd class={expiry?.warn ? "text-amber-600 dark:text-amber-400" : ""} title={info.tailscale.key_expiry ?? ""}>
            {expiry ? expiry.text : "No expiry reported"}
          </dd>
          {#if info.tailscale.exit_node}
            <dt class="text-muted-foreground">Exit node</dt><dd>{info.tailscale.exit_node}</dd>
          {/if}
          <dt class="text-muted-foreground">Peers</dt>
          <dd>{info.tailscale.peers_online} online of {info.tailscale.peers}</dd>
          <dt class="text-muted-foreground">Version</dt><dd>{info.tailscale.version || "Not reported"}</dd>
        </dl>
      {/if}
    </section>
  {/if}
</div>
