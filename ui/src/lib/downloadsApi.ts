import { apiFetch } from "./uiAuth";
import type { ComponentFile, ComponentSlot, ProjectorChoice } from "./configApi";
import type { ModelFileInfo } from "./types";

export type JobState = "queued" | "downloading" | "verifying" | "done" | "failed" | "cancelled";

export interface JobFile {
  /** Path in the repo. */
  path: string;
  /** Path relative to the models directory. */
  dest: string;
  size: number;
  done: number;
}

export interface DownloadJob {
  id: string;
  repo: string;
  commit: string;
  name: string;
  state: JobState;
  error?: string;
  files: JobFile[];
  bytes_done: number;
  bytes_total: number;
  bytes_per_sec: number;
  created: string;
  finished?: string;
}

export interface LocalFile {
  /** Relative to the models directory, with forward slashes. */
  path: string;
  size: number;
  modified: string;
  partial?: boolean;
  link?: boolean;
  busy?: boolean;
  used_by: string[];
  /** What a finished GGUF file says about itself; on the first part of a split one. */
  info?: ModelFileInfo;
}

export interface DownloadsStatus {
  enabled: boolean;
  reason?: string;
  dir?: string;
  free_bytes?: number;
  has_token: boolean;
  /** A listed file can be added to the configuration as a model. */
  can_add?: boolean;
  jobs: DownloadJob[];
  files: LocalFile[];
}

export type GroupKind = "model" | "projector" | "other";

/** One thing to download: a model with every part of a split GGUF, or one file. */
export interface RepoGroup {
  name: string;
  kind: GroupKind;
  quant?: string;
  size: number;
  files: string[];
}

export interface RepoListing {
  repo: string;
  commit: string;
  gated: boolean;
  quant?: string;
  groups: RepoGroup[];
}

export class DownloadError extends Error {
  constructor(
    message: string,
    public readonly status: number,
  ) {
    super(message);
  }
}

async function errorMessage(response: Response): Promise<string> {
  try {
    const body = await response.json();
    const message = body?.error?.message ?? body?.error;
    if (typeof message === "string" && message !== "") return message;
  } catch {
    // not JSON: fall through to the status line
  }
  return `HTTP ${response.status}`;
}

export async function check(response: Response): Promise<Response> {
  if (!response.ok) throw new DownloadError(await errorMessage(response), response.status);
  return response;
}

export async function fetchDownloads(signal?: AbortSignal): Promise<DownloadsStatus> {
  const response = await check(await apiFetch("/api/downloads", { signal }));
  return (await response.json()) as DownloadsStatus;
}

export async function lookupRepo(spec: string): Promise<RepoListing> {
  const response = await check(await apiFetch("/api/downloads/repo?repo=" + encodeURIComponent(spec)));
  return (await response.json()) as RepoListing;
}

export async function startDownload(repo: string, commit: string, files: string[], subdir: string): Promise<DownloadJob> {
  const response = await check(
    await apiFetch("/api/downloads", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ repo, revision: commit, files, subdir }),
    }),
  );
  return (await response.json()) as DownloadJob;
}

/** Cancels a queued or running download, or forgets a finished one. */
export async function removeJob(id: string): Promise<void> {
  await check(await apiFetch("/api/downloads/jobs/" + encodeURIComponent(id), { method: "DELETE" }));
}

// A file's path may hold slashes; the server route takes the rest of the
// path, so each segment is encoded on its own.
export async function deleteFile(path: string, force = false): Promise<void> {
  const encoded = path.split("/").map(encodeURIComponent).join("/");
  const target = "/api/downloads/files/" + encoded + (force ? "?force=true" : "");
  await check(await apiFetch(target, { method: "DELETE" }));
}

/** Binary units, because that is how model sizes and memory are quoted. */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "unknown";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  const precision = unit === 0 || value >= 100 ? 0 : value >= 10 ? 1 : 2;
  return `${value.toFixed(precision)} ${units[unit]}`;
}

export function isActive(job: DownloadJob): boolean {
  return job.state === "queued" || job.state === "downloading" || job.state === "verifying";
}

/** Whole percent, never 100 until the job is done. */
export function jobPercent(job: DownloadJob): number {
  if (job.state === "done") return 100;
  if (job.bytes_total <= 0) return 0;
  return Math.min(99, Math.floor((job.bytes_done / job.bytes_total) * 100));
}

function formatRemaining(seconds: number): string {
  if (seconds < 60) return "under a minute left";
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min left`;
  const hours = Math.floor(minutes / 60);
  return `${hours} h ${minutes % 60} min left`;
}

/** The one line under a job's progress bar. */
export function jobSummary(job: DownloadJob): string {
  const amount = `${formatBytes(job.bytes_done)} of ${formatBytes(job.bytes_total)}`;
  switch (job.state) {
    case "queued":
      return `Waiting for the download ahead of it. ${formatBytes(job.bytes_total)}`;
    case "verifying":
      return `Checking what was already downloaded. ${amount}`;
    case "downloading": {
      if (job.bytes_per_sec <= 0) return amount;
      const remaining = (job.bytes_total - job.bytes_done) / job.bytes_per_sec;
      return `${amount} · ${formatBytes(job.bytes_per_sec)}/s · ${formatRemaining(remaining)}`;
    }
    case "done":
      return `Downloaded and checked. ${formatBytes(job.bytes_total)}`;
    case "cancelled":
      return `Cancelled at ${amount}. Downloading it again continues from there.`;
    case "failed":
      return job.error ?? "Failed";
  }
}

export type GroupStatus = "downloaded" | "active" | "available";

function destOf(file: string, subdir: string): string {
  const base = file.slice(file.lastIndexOf("/") + 1);
  const folder = subdir.trim().replace(/^\/+|\/+$/g, "");
  return folder ? `${folder}/${base}` : base;
}

/** Where a group stands in the models directory, for the folder it would go to. */
export function groupStatus(group: RepoGroup, subdir: string, status: DownloadsStatus): GroupStatus {
  const dests = group.files.map((f) => destOf(f, subdir));
  const active = status.jobs.some((job) => isActive(job) && job.files.some((f) => dests.includes(f.dest)));
  if (active) return "active";
  const present = new Set(status.files.filter((f) => !f.partial).map((f) => f.path));
  return dests.every((d) => present.has(d)) ? "downloaded" : "available";
}

/** Joins the models directory and a listed path with the directory's own separator. */
export function absolutePath(dir: string, path: string): string {
  const windows = dir.includes("\\") && !dir.includes("/");
  const separator = windows ? "\\" : "/";
  const base = dir.endsWith(separator) ? dir.slice(0, -1) : dir;
  return base + separator + (windows ? path.replaceAll("/", "\\") : path);
}

export interface DraftCapacity {
  pool: string;
  value: number;
  /** What the copied model declares. */
  copied: number;
  /** The copied value moved by the difference in file size, when that could be worked out. */
  estimate?: number;
}

export interface ModelTemplate {
  id: string;
  name?: string;
}

/** A model the server would add for a file, with the text it would write. */
export interface ModelDraft {
  file: string;
  size: number;
  from: string;
  id: string;
  name: string;
  description: string;
  capacities: DraftCapacity[];
  templates: ModelTemplate[];
  /** The llama-server programs on the machine that can run the file without copying a model. */
  servers: string[];
  /** The one the draft uses; absent for a copy. */
  server?: string;
  /** The vision projector the new model loads, relative to the models directory; "" for none. */
  projector: string;
  /** Set instead when that projector lies outside the models directory. */
  projector_path?: string;
  /** Says when the copied model's projector was left out. */
  projector_note?: string;
  projectors: ProjectorChoice[];
  /** The server the new model runs, the copied model's. */
  engine?: string;
  /** Set when the copied model is an image model: the files it loads and the choices for them. */
  component_slots?: ComponentSlot[];
  component_files?: ComponentFile[];
  /** The voices the copied audio model lists in the config. */
  voices?: string[];
  source?: string;
  block?: string;
  /** Why the draft cannot be saved as it is. */
  problem?: string;
}

/** Fields left out take the values the server suggests. */
export interface AddModelRequest {
  file: string;
  from?: string;
  /** Starts the model from scratch with one of the draft's servers, instead of copying one. */
  server?: string;
  id?: string;
  name?: string;
  description?: string;
  capacities?: Record<string, number>;
  /** Seconds idle before unloading; left out, the copied model's. */
  ttl?: number;
  /** llama-server options to set in the copied cmd, by option key. "" takes one out. */
  options?: Record<string, string>;
  /** A projector file relative to the models directory, or "" for none; left out, the copied model's. */
  projector?: string;
  /** An image model's files by role, relative to the models directory; a role left out keeps the copied model's. */
  components?: Record<string, string>;
}

async function postModel(path: string, request: AddModelRequest, signal?: AbortSignal): Promise<ModelDraft> {
  const response = await check(
    await apiFetch(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(request),
      signal,
    }),
  );
  return (await response.json()) as ModelDraft;
}

/** Works out the model without writing it. */
export function draftModel(request: AddModelRequest, signal?: AbortSignal): Promise<ModelDraft> {
  return postModel("/api/config/models/draft", request, signal);
}

export function addModel(request: AddModelRequest): Promise<ModelDraft> {
  return postModel("/api/config/models", request);
}

const splitPart = /-(\d{5})-of-(\d{5})\.gguf$/i;

/**
 * Whether a listed file can become a model: a finished GGUF, by its first
 * part when it is split. A file a model already uses can be added again,
 * which is how one file gets a second configuration. Projectors are loaded
 * beside a model, not as one.
 */
export function canAddFile(file: LocalFile): boolean {
  const name = file.path.slice(file.path.lastIndexOf("/") + 1).toLowerCase();
  if (file.partial || file.busy || !name.endsWith(".gguf")) return false;
  if (name.includes("mmproj") || file.info?.kind === "projector") return false;
  const part = splitPart.exec(name);
  return part === null || Number(part[1]) === 1;
}

/** How a capacity value came about, for the line under its field. */
export function capacityHint(capacity: DraftCapacity, value: number, from: string): string {
  if (from === "") {
    if (capacity.estimate === undefined) return "What the model takes from this pool; 0 when it does not use it.";
    return value === capacity.estimate
      ? "Estimated from the file size. The context takes more on top. Not measured."
      : `The estimate from the file size was ${capacity.estimate}.`;
  }
  if (capacity.estimate !== undefined && value === capacity.estimate) {
    return `Estimated: ${from} declares ${capacity.copied}, moved by the difference in file size. Not measured.`;
  }
  if (value === capacity.copied) return `Copied from ${from}. Not measured for this file.`;
  if (capacity.estimate !== undefined) return `The estimate was ${capacity.estimate}; ${from} declares ${capacity.copied}.`;
  return `${from} declares ${capacity.copied}.`;
}
