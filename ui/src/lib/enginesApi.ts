import { apiFetch } from "./uiAuth";
import { check } from "./downloadsApi";

export type EngineJobState = "downloading" | "unpacking" | "testing" | "done" | "failed" | "cancelled";

export interface EngineJob {
  variant: string;
  label: string;
  /** The release's tag, such as b12977 or v0.9.8. */
  build: string;
  /** The version release the build was published as, such as v1.1.1. */
  version?: string;
  state: EngineJobState;
  error?: string;
  bytes_done: number;
  bytes_total: number;
}

export interface EngineBuild {
  build: string;
  version?: string;
  installed: string;
  current: boolean;
  /** The GPUs the build found when it was tried out. */
  devices?: string[];
}

export interface InstalledEngine {
  variant: string;
  label: string;
  /** The server a model's cmd names. It runs the current build. */
  server: string;
  builds: EngineBuild[];
  used_by: string[];
}

/** One inference server llama-swap can install, and what of it is installed. */
export interface EngineProject {
  /** llama.cpp, stable-diffusion.cpp or audio.cpp. */
  project: string;
  /** Which models it runs. */
  for: "text" | "images" | "speech" | string;
  /** The program a model's cmd starts, such as sd-server. */
  server: string;
  /** The GitHub repository the builds come from. */
  repo: string;
  /** Why it cannot be installed on this machine. */
  reason?: string;
  installed: InstalledEngine[];
  job?: EngineJob;
}

export interface EnginesStatus {
  enabled: boolean;
  reason?: string;
  dir?: string;
  platform?: string;
  free_bytes?: number;
  projects: EngineProject[];
}

export interface EngineVariant {
  variant: string;
  label: string;
  size: number;
  /** best: the one to take on this machine. no: it has nothing to run on here. */
  fit: "best" | "works" | "no";
  note: string;
}

export interface EngineRelease {
  build: string;
  version?: string;
  published: string;
  variants: EngineVariant[];
}

export interface EngineReleases {
  /** The build to take: for llama.cpp, that of its latest version release. */
  stable: EngineRelease;
  /** The latest build, when it is not the stable one. */
  newest?: EngineRelease;
}

function projectPath(project: string): string {
  return `/api/engines/${encodeURIComponent(project)}`;
}

export async function fetchEngines(): Promise<EnginesStatus> {
  return (await (await check(await apiFetch("/api/engines"))).json()) as EnginesStatus;
}

export async function fetchEngineReleases(project: string): Promise<EngineReleases> {
  return (await (await check(await apiFetch(projectPath(project) + "/releases"))).json()) as EngineReleases;
}

export async function installEngine(project: string, variant: string, build: string): Promise<void> {
  await check(
    await apiFetch(projectPath(project), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ variant, build }),
    }),
  );
}

function buildPath(project: string, variant: string, build: string): string {
  return `${projectPath(project)}/${encodeURIComponent(variant)}/${encodeURIComponent(build)}`;
}

export async function useEngine(project: string, variant: string, build: string): Promise<void> {
  await check(await apiFetch(buildPath(project, variant, build) + "/use", { method: "POST" }));
}

export async function removeEngine(project: string, variant: string, build: string): Promise<void> {
  await check(await apiFetch(buildPath(project, variant, build), { method: "DELETE" }));
}

/** Stops a running install, or clears away the last one. */
export async function dismissEngineJob(project: string): Promise<void> {
  await check(await apiFetch(projectPath(project) + "/job", { method: "DELETE" }));
}

/** What each project runs, for people. */
export const projectPurpose: Record<string, string> = {
  "llama.cpp": "Runs text models, and vision and embedding models with them.",
  "stable-diffusion.cpp": "Runs image models: text to image and image editing.",
  "audio.cpp": "Runs speech models: text to speech, transcription and voice chat.",
};

/**
 * Orders builds by the numbers in their names, as the server does, so that
 * b9999 comes before b12977 and v0.9.8 before v0.9.10.
 */
export function compareBuilds(a: string, b: string): number {
  const parts = (s: string) => s.match(/\d+|\D+/g) ?? [];
  const pa = parts(a);
  const pb = parts(b);
  for (let i = 0; i < Math.min(pa.length, pb.length); i++) {
    const x = pa[i];
    const y = pb[i];
    if (/^\d/.test(x) && /^\d/.test(y)) {
      const nx = x.replace(/^0+/, "");
      const ny = y.replace(/^0+/, "");
      if (nx.length !== ny.length) return nx.length - ny.length;
      if (nx !== ny) return nx < ny ? -1 : 1;
    } else if (x !== y) {
      return x < y ? -1 : 1;
    }
  }
  return pa.length - pb.length;
}

export function isEngineJobActive(job: EngineJob | undefined): boolean {
  return job?.state === "downloading" || job?.state === "unpacking" || job?.state === "testing";
}

/** How a build is named for people: by its version when it has one. */
export function buildName(build: { build: string; version?: string }): string {
  return build.version ? `${build.version} (${build.build})` : build.build;
}

export function engineJobPercent(job: EngineJob): number {
  if (job.state === "done") return 100;
  if (job.bytes_total <= 0) return 0;
  return Math.min(100, Math.floor((job.bytes_done / job.bytes_total) * 100));
}

/**
 * What installing a variant of a release would do here. "older" is a build
 * from before the current one, which can be installed but is no update.
 */
export function variantState(project: EngineProject, variant: string, build: string): "new" | "installed" | "update" | "older" {
  const have = project.installed.find((v) => v.variant === variant);
  if (!have) return "new";
  if (have.builds.some((b) => b.build === build)) return "installed";
  const current = have.builds.find((b) => b.current) ?? have.builds[0];
  return compareBuilds(build, current.build) > 0 ? "update" : "older";
}
