import { apiFetch } from "./uiAuth";
import { check } from "./downloadsApi";

export type EngineJobState = "downloading" | "unpacking" | "testing" | "done" | "failed" | "cancelled";

export interface EngineJob {
  variant: string;
  label: string;
  /** llama.cpp's tag, such as b12977. */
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
  /** The llama-server a model's cmd names. It runs the current build. */
  server: string;
  builds: EngineBuild[];
  used_by: string[];
}

export interface EnginesStatus {
  enabled: boolean;
  reason?: string;
  dir?: string;
  platform?: string;
  free_bytes?: number;
  installed: InstalledEngine[];
  job?: EngineJob;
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
  stable: EngineRelease;
  /** llama.cpp's latest build, when it is not the stable one. */
  newest?: EngineRelease;
}

export async function fetchEngines(): Promise<EnginesStatus> {
  return (await (await check(await apiFetch("/api/engines"))).json()) as EnginesStatus;
}

export async function fetchEngineReleases(): Promise<EngineReleases> {
  return (await (await check(await apiFetch("/api/engines/releases"))).json()) as EngineReleases;
}

export async function installEngine(variant: string, build: string): Promise<void> {
  await check(
    await apiFetch("/api/engines", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ variant, build }),
    }),
  );
}

function buildPath(variant: string, build: string): string {
  return `/api/engines/${encodeURIComponent(variant)}/${encodeURIComponent(build)}`;
}

export async function useEngine(variant: string, build: string): Promise<void> {
  await check(await apiFetch(buildPath(variant, build) + "/use", { method: "POST" }));
}

export async function removeEngine(variant: string, build: string): Promise<void> {
  await check(await apiFetch(buildPath(variant, build), { method: "DELETE" }));
}

/** Stops a running install, or clears away the last one. */
export async function dismissEngineJob(): Promise<void> {
  await check(await apiFetch("/api/engines/job", { method: "DELETE" }));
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
export function variantState(status: EnginesStatus, variant: string, build: string): "new" | "installed" | "update" | "older" {
  const have = status.installed.find((v) => v.variant === variant);
  if (!have) return "new";
  if (have.builds.some((b) => b.build === build)) return "installed";
  const current = have.builds.find((b) => b.current) ?? have.builds[0];
  return Number(build.slice(1)) > Number(current.build.slice(1)) ? "update" : "older";
}
