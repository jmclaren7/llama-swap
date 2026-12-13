import { apiFetch } from "./uiAuth";
import { check } from "./downloadsApi";

/** One llama-server argument the config editor can set on a model. */
export interface ModelOption {
  key: string;
  group: string;
  label: string;
  help?: string;
  kind: "choice" | "int" | "float" | "switch";
  flags: string[];
  off_flags?: string[];
  choices?: string[];
  choice_labels?: Record<string, string>;
  /** A choice that can hold several values joined by commas. */
  list?: boolean;
  min?: number;
  max?: number;
  /** Values an int option accepts beside a number. */
  words?: string[];
  unit?: string;
  /** What llama-server does when the argument is absent. */
  default?: string;
  /** The file feature this option is about. */
  for?: string;
}

export interface ModelCapacity {
  pool: string;
  value: number;
}

/** How a model is written in the config. */
export interface ModelSettings {
  id: string;
  source: string;
  block: string;
  editable: boolean;
  reason?: string;
  name: string;
  description: string;
  ttl: number;
  capacities: ModelCapacity[];
  /** The llama-server options the cmd sets, by option key. */
  options: Record<string, string>;
}

/** Fields left out stay as they are in the config. */
export interface ModelUpdate {
  name?: string;
  description?: string;
  ttl?: number;
  capacities?: Record<string, number>;
  options?: Record<string, string>;
}

export interface ModelChange {
  id: string;
  source: string;
  before: string;
  after: string;
  changed: boolean;
}

let catalog: Promise<ModelOption[]> | undefined;

/** The options catalog. It is the same for every model, so it is fetched once. */
export function listModelOptions(): Promise<ModelOption[]> {
  catalog ??= (async () => {
    const response = await check(await apiFetch("/api/config/options"));
    return ((await response.json()) as { options: ModelOption[] }).options;
  })();
  // A failed fetch is not kept, so the next caller tries again.
  catalog.catch(() => (catalog = undefined));
  return catalog;
}

// A model ID may hold slashes; the server route takes the rest of the path,
// so each segment is encoded on its own.
function modelPath(id: string, dryRun = false): string {
  return "/api/config/models/" + id.split("/").map(encodeURIComponent).join("/") + (dryRun ? "?dry_run=true" : "");
}

export async function fetchModelSettings(id: string): Promise<ModelSettings> {
  const response = await check(await apiFetch(modelPath(id)));
  return (await response.json()) as ModelSettings;
}

/** With dryRun the server runs every check and writes nothing. */
export async function updateModel(id: string, update: ModelUpdate, dryRun: boolean, signal?: AbortSignal): Promise<ModelChange> {
  const response = await check(
    await apiFetch(modelPath(id, dryRun), {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(update),
      signal,
    }),
  );
  return (await response.json()) as ModelChange;
}

export async function removeModel(id: string, dryRun: boolean): Promise<ModelChange> {
  const response = await check(await apiFetch(modelPath(id, dryRun), { method: "DELETE" }));
  return (await response.json()) as ModelChange;
}

export interface OptionGroup {
  group: string;
  options: ModelOption[];
}

/** The catalog in its groups, in catalog order. */
export function groupOptions(options: ModelOption[]): OptionGroup[] {
  const groups: OptionGroup[] = [];
  for (const option of options) {
    let group = groups.find((g) => g.group === option.group);
    if (!group) groups.push((group = { group: option.group, options: [] }));
    group.options.push(option);
  }
  return groups;
}

/**
 * The options worth putting in front of the rest for a model: the context
 * size, and the ones about something its file has (an MTP head, an n-gram
 * table, experts).
 */
export function featuredOptions(options: ModelOption[], features: string[]): ModelOption[] {
  return options.filter((o) => o.key === "ctx-size" || (o.for !== undefined && features.includes(o.for)));
}

/**
 * What to send for the options: only the ones that differ from what the cmd
 * sets now. An option cleared in the form is sent as "", which takes the
 * argument out.
 */
export function optionChanges(base: Record<string, string>, values: Record<string, string>): Record<string, string> {
  const changes: Record<string, string> = {};
  for (const key of new Set([...Object.keys(base), ...Object.keys(values)])) {
    const now = (values[key] ?? "").trim();
    if (now !== (base[key] ?? "")) changes[key] = now;
  }
  return changes;
}

/** The entries of a choice's menu: the catalog's, plus a value the cmd sets that is not among them. */
export function optionChoices(option: ModelOption, current: string): { value: string; label: string }[] {
  const choices = (option.kind === "switch" ? ["on", "off"] : (option.choices ?? [])).map((value) => ({
    value,
    label: option.choice_labels?.[value] ?? value,
  }));
  if (current !== "" && !choices.some((c) => c.value === current)) choices.push({ value: current, label: current });
  return choices;
}

/** The first thing wrong with a typed number, or "" when it can be sent. The server checks again. */
export function optionProblem(option: ModelOption, value: string): string {
  const text = value.trim();
  if (text === "" || (option.kind !== "int" && option.kind !== "float")) return "";
  if (option.words?.includes(text)) return "";
  const pattern = option.kind === "int" ? /^-?\d+$/ : /^-?\d+(\.\d+)?$/;
  if (!pattern.test(text)) return `${option.label} must be a ${option.kind === "int" ? "whole " : ""}number.`;
  const n = Number(text);
  if (option.min !== undefined && n < option.min) return `${option.label} must be at least ${option.min}.`;
  if (option.max !== undefined && n > option.max) return `${option.label} must be at most ${option.max}.`;
  return "";
}
