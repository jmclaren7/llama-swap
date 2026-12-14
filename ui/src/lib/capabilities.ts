import type { Model, ModelFileInfo } from "./types";

// Canonical capability key -> human label. Shared by the model Details tab
// and the Models list so labels live in exactly one place.
export const capabilityLabels: Record<string, string> = {
  vision: "Vision",
  audio_transcriptions: "Transcription",
  audio_speech: "Speech",
  image_generation: "Image Gen",
  image_to_image: "Img→Img",
  function_calling: "Function Calling",
  reranker: "Reranker",
  embeddings: "Embeddings",
  decisions: "Decisions",
};

export interface CapabilityBadge {
  key: string;
  label: string;
  // hover text
  title?: string;
  // a capability the cmd turns on that no running server has confirmed yet,
  // or a feature the file has that the cmd leaves unused
  muted?: boolean;
}

type CapabilitySource = Pick<Model, "capabilities" | "info">;

// The capabilities to show for a model: what its server reported, plus what
// its cmd turns on. The second part is known before the model was ever
// loaded and after a restart, when nothing has been reported yet.
export function knownCapabilities(model: CapabilitySource): Record<string, boolean> {
  const caps: Record<string, boolean> = {};
  for (const [key, value] of Object.entries(model.capabilities ?? {})) {
    if (value) caps[key] = true;
  }
  for (const key of model.info?.capabilities ?? []) caps[key] = true;
  return caps;
}

function isReported(model: CapabilitySource, key: string): boolean {
  return !!(model.capabilities as Record<string, boolean> | undefined)?.[key];
}

// Formats a token count as a compact context-window badge. Uses decimal units
// (128000 -> "128K", 1000000 -> "1M") to match the conventional "128K context"
// wording used by llama.cpp and OpenAI-compatible listings. A size that is
// only round in binary units is shown in those instead (65536 -> "64K",
// 1048576 -> "1M"), because that is how it was set.
export function formatContextLength(tokens: number): string {
  if (tokens <= 0) return "";
  if (tokens % 1000 !== 0 && tokens % 1024 === 0) {
    const k = tokens / 1024;
    return k % 1024 === 0 ? `${k / 1024}M` : `${k}K`;
  }
  if (tokens >= 1_000_000) {
    const m = tokens / 1_000_000;
    return Number.isInteger(m) ? `${m}M` : `${m.toFixed(1)}M`;
  }
  if (tokens >= 1_000) {
    const k = tokens / 1_000;
    return Number.isInteger(k) ? `${k}K` : `${Math.round(k)}K`;
  }
  return String(tokens);
}

// Muted pastel background/text classes per capability badge key, so each is
// visually distinct on the Models list. Low-opacity backgrounds keep the look
// soft; the 700/300 text shades keep contrast in light and dark mode.
export const capabilityBadgeClass: Record<string, string> = {
  vision: "bg-violet-500/15 text-violet-700 dark:text-violet-300",
  audio_transcriptions: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
  audio_speech: "bg-rose-500/15 text-rose-700 dark:text-rose-300",
  image_generation: "bg-fuchsia-500/15 text-fuchsia-700 dark:text-fuchsia-300",
  image_to_image: "bg-orange-500/15 text-orange-700 dark:text-orange-300",
  function_calling: "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300",
  reranker: "bg-indigo-500/15 text-indigo-700 dark:text-indigo-300",
  embeddings: "bg-teal-500/15 text-teal-700 dark:text-teal-300",
  decisions: "bg-blue-500/15 text-blue-700 dark:text-blue-300",
  context: "bg-sky-500/15 text-sky-700 dark:text-sky-300",
  // model features, by feature key
  moe: "bg-cyan-500/15 text-cyan-700 dark:text-cyan-300",
  cpu_moe: "bg-cyan-500/15 text-cyan-700 dark:text-cyan-300",
  mtp: "bg-lime-500/15 text-lime-700 dark:text-lime-300",
  ngram: "bg-yellow-500/15 text-yellow-700 dark:text-yellow-300",
  spec: "bg-lime-500/15 text-lime-700 dark:text-lime-300",
  draft: "bg-lime-500/15 text-lime-700 dark:text-lime-300",
  backend: "bg-slate-500/15 text-slate-700 dark:text-slate-300",
  slots: "bg-pink-500/15 text-pink-700 dark:text-pink-300",
  kv: "bg-purple-500/15 text-purple-700 dark:text-purple-300",
  lora: "bg-red-500/15 text-red-700 dark:text-red-300",
  // image model features
  steps: "bg-pink-500/15 text-pink-700 dark:text-pink-300",
  residency: "bg-yellow-500/15 text-yellow-700 dark:text-yellow-300",
  offload: "bg-cyan-500/15 text-cyan-700 dark:text-cyan-300",
  // audio model features
  family: "bg-stone-500/15 text-stone-700 dark:text-stone-300",
  task: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
  voice: "bg-rose-500/15 text-rose-700 dark:text-rose-300",
  streaming: "bg-sky-500/15 text-sky-700 dark:text-sky-300",
  audio_in: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
  audio: "bg-rose-500/15 text-rose-700 dark:text-rose-300",
};

// Classes for a badge: its color, and a dashed outline in place of the fill
// when it is muted.
export function badgeClass(badge: CapabilityBadge): string {
  if (badge.muted) return "border border-dashed border-current/40 bg-transparent opacity-70";
  return capabilityBadgeClass[badge.key] ?? "";
}

// The badge of a projector file. One that declares only an audio encoder
// gives a model hearing, not sight.
function projectorBadge(file: ModelFileInfo): CapabilityBadge {
  if (file.audio && !file.vision) {
    return { key: "audio_in", label: "Audio projector", title: "Loaded beside a model with --mmproj to give it audio input" };
  }
  if (file.audio) {
    return { key: "vision", label: "Vision and audio projector", title: "Loaded beside a model with --mmproj to give it image and audio input" };
  }
  return { key: "vision", label: "Vision projector", title: "Loaded beside a model with --mmproj to give it image input" };
}

// Badges for what a GGUF file is: its size label and quantization, then what
// it can do. Used where there is a file but no model, on the Downloads page.
export function fileBadges(file: ModelFileInfo | undefined): CapabilityBadge[] {
  if (!file) return [];
  const badges: CapabilityBadge[] = [];
  if (file.kind === "projector") badges.push(projectorBadge(file));
  if (file.kind === "embedding") badges.push({ key: "embeddings", label: "Embeddings" });
  if (file.kind === "audio") {
    badges.push({
      key: "audio",
      label: "audio.cpp model",
      title: "Runs on audio.cpp's audiocpp_server. llama-server cannot load it",
    });
    if (file.family) badges.push({ key: "family", label: file.family, title: "The audio.cpp model family, which the cmd names with --family" });
  }
  if (file.kind === "diffusion") {
    badges.push({
      key: "image_generation",
      label: "Diffusion model",
      title: "The core of an image model. stable-diffusion.cpp runs it with a VAE and a text encoder beside it",
    });
  }
  if (file.size_label) badges.push({ key: "file:size", label: file.size_label, title: "Parameters" });
  if (file.quant) badges.push({ key: "file:quant", label: file.quant, title: "Quantization" });
  for (const feature of file.features ?? []) {
    badges.push({ key: feature.key, label: feature.label, title: feature.detail });
  }
  const ctx = file.train_context ?? 0;
  if (ctx > 0) badges.push({ key: "context", label: formatContextLength(ctx), title: "Context length the model was trained with" });
  return badges;
}

// Returns the capability badges for a Models list row: every reported
// capability in canonical order (mirroring the Details tab tag set), with the
// context window last so it sits on the right of the group.
//
// Capabilities and the context come from the running server when it has
// reported them, and from the model's cmd otherwise. Features come from the
// model's file and cmd. `all` adds the features the cmd leaves unused.
export function listCapabilityBadges(
  model: Pick<Model, "capabilities" | "context_length" | "info">,
  options: { all?: boolean } = {},
): CapabilityBadge[] {
  const badges: CapabilityBadge[] = [];

  const caps = knownCapabilities(model);
  for (const key of Object.keys(capabilityLabels)) {
    if (!caps[key]) continue;
    const reported = isReported(model, key);
    badges.push({
      key,
      label: capabilityLabels[key],
      title: reported ? undefined : "Turned on in the model's cmd. The server confirms it when the model is loaded.",
    });
  }

  for (const feature of model.info?.features ?? []) {
    if (feature.off && !options.all) continue;
    badges.push({
      key: feature.key,
      label: feature.off ? `${feature.label} off` : feature.label,
      title: feature.detail,
      muted: feature.off,
    });
  }

  const reportedCtx = model.context_length ?? 0;
  const ctx = reportedCtx || (model.info?.context ?? 0);
  if (ctx > 0) {
    badges.push({
      key: "context",
      label: formatContextLength(ctx),
      title: reportedCtx > 0 ? undefined : "The context size the cmd asks for (--ctx-size)",
    });
  }

  return badges;
}
