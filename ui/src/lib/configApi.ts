import { apiFetch } from "./uiAuth";
import { check } from "./downloadsApi";

/** One server argument the config editor can set on a model. */
export interface ModelOption {
  key: string;
  group: string;
  label: string;
  help?: string;
  /** text: a short name, such as a voice, that has to match pattern. */
  kind: "choice" | "int" | "float" | "switch" | "text";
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
  /** The regular expression a text option's value has to match. */
  pattern?: string;
  unit?: string;
  /** What the server does when the argument is absent. */
  default?: string;
  /** The file feature this option is about. */
  for?: string;
  /** The server the option belongs to; absent for llama-server. */
  engine?: string;
}

/** One kind of file an image model loads beside its diffusion model, and the file its cmd names. */
export interface ComponentSlot {
  role: string;
  label: string;
  /** The file the cmd names, as a full path; "" for none. */
  path: string;
  /** That file relative to the models directory; "" for none or one from elsewhere. */
  current: string;
}

/** A file in the models directory a component slot can be set to. */
export interface ComponentFile {
  file: string;
  size: number;
}

export interface ModelCapacity {
  pool: string;
  value: number;
}

/** A projector file in the models directory and how it fits one model. */
export interface ProjectorChoice {
  /** Relative to the models directory. */
  file: string;
  /** The model the projector says it was made for. */
  name?: string;
  size: number;
  /** yes: made for the model. maybe: the same width under another name. no: cannot be loaded with it. */
  fit: "yes" | "maybe" | "no";
  note?: string;
}

export interface ModelProjectors {
  /** The projector the cmd loads, relative to the models directory; "" for none or one from elsewhere. */
  current: string;
  choices: ProjectorChoice[];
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
  /** The options of the model's server that the cmd sets, by option key. */
  options: Record<string, string>;
  /** The vision projector the cmd loads, as a full path; "" when it loads none. */
  projector: string;
  /** Absent when llama-swap runs without -models-dir, where a projector is picked from. */
  projectors?: ModelProjectors;
  /** The server the cmd runs, which decides the options it takes. */
  engine: string;
  /** Set for an image model: the files it loads beside its diffusion model. */
  component_slots?: ComponentSlot[];
  /** The files a slot can be set to. Absent without -models-dir. */
  component_files?: ComponentFile[];
  /** The voices the config lists for an audio model. */
  voices?: string[];
}

/** Fields left out stay as they are in the config. */
export interface ModelUpdate {
  name?: string;
  description?: string;
  ttl?: number;
  capacities?: Record<string, number>;
  options?: Record<string, string>;
  /** A projector file relative to the models directory; "" takes the projector out. */
  projector?: string;
  /** An image model's files by role, relative to the models directory; "" takes one out. */
  components?: Record<string, string>;
}

export interface ModelChange {
  id: string;
  source: string;
  before: string;
  after: string;
  changed: boolean;
  /** For a dry run: the loaded models saving would stop. null when the server cannot tell. */
  stops?: string[] | null;
}

const stopsThisModel = "The model is loaded. Saving stops it, and it starts with the new settings on its next request.";

/**
 * What saving a change does to loaded models, from its dry run. A reload
 * keeps every model whose own settings stay the same, so a new name or
 * description stops nothing. "" when there is nothing to say.
 */
export function stopNote(id: string, loaded: boolean, stops: string[] | null | undefined): string {
  if (stops == null) return loaded ? stopsThisModel : "";
  const notes: string[] = [];
  if (stops.includes(id)) notes.push(stopsThisModel);
  else if (loaded) notes.push("The model stays loaded: this change does not need a restart.");
  const others = stops.filter((s) => s !== id);
  if (others.length > 0) notes.push(`Saving also stops ${others.join(", ")}.`);
  return notes.join(" ");
}

/** The line shown after a save, given the dry run that preceded it. */
export function savedNote(source: string, id: string, loaded: boolean, stops: string[] | null | undefined): string {
  let after: string;
  if (!loaded) after = "It applies the next time the model is loaded.";
  else if (stops == null || stops.includes(id)) after = "The model is stopped, and starts with the new settings on its next request.";
  else after = "The model kept running.";
  return `Saved to ${source}. ${after}`;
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

/** The first thing wrong with a typed value, or "" when it can be sent. The server checks again. */
export function optionProblem(option: ModelOption, value: string): string {
  const text = value.trim();
  if (text !== "" && option.kind === "text") {
    if (option.pattern && !new RegExp(option.pattern).test(text)) {
      return `${option.label} is a name without spaces, made of letters, digits and a few signs such as _ and -.`;
    }
    return "";
  }
  if (text === "" || (option.kind !== "int" && option.kind !== "float")) return "";
  if (option.words?.includes(text)) return "";
  const pattern = option.kind === "int" ? /^-?\d+$/ : /^-?\d+(\.\d+)?$/;
  if (!pattern.test(text)) return `${option.label} must be a ${option.kind === "int" ? "whole " : ""}number.`;
  const n = Number(text);
  if (option.min !== undefined && n < option.min) return `${option.label} must be at least ${option.min}.`;
  if (option.max !== undefined && n > option.max) return `${option.label} must be at most ${option.max}.`;
  return "";
}

/** The menu line for a projector file. */
export function projectorLabel(choice: ProjectorChoice): string {
  if (choice.fit === "yes") return `${choice.file} (made for this model)`;
  if (choice.fit === "no") return `${choice.file} (does not fit${choice.note ? `: ${choice.note}` : ""})`;
  return choice.note ? `${choice.file} (${choice.note})` : choice.file;
}

/**
 * What a projector field starts from: the file in the models directory, or
 * the full path of one the cmd loads from somewhere else, or "" for none. A
 * full path never equals a choice, so it stands for "leave it as it is".
 */
export function projectorBase(projector: string, current: string): string {
  return current || projector || "";
}

/** Whether a field value is a projector outside the models directory, which can be kept but not picked. */
export function isOutsideProjector(value: string, choices: ProjectorChoice[]): boolean {
  return value !== "" && !choices.some((c) => c.file === value);
}

export const imageEngine = "sd-server";
export const audioEngine = "audiocpp_server";

const llamaEngine = "llama-server";

/**
 * The options of one server. An option without an engine is llama-server's,
 * and so is a model whose server the catalog does not know.
 */
export function optionsForEngine(options: ModelOption[], engine: string | undefined): ModelOption[] {
  const wanted = engine === imageEngine || engine === audioEngine ? engine : llamaEngine;
  return options.filter((o) => (o.engine ?? llamaEngine) === wanted);
}

/** The server whose options a model takes, for the heading above them. */
export function engineName(engine: string | undefined): string {
  return engine === imageEngine || engine === audioEngine ? engine : llamaEngine;
}

/** Whether a model's server loads a projector beside the model, which only llama-server does. */
export function takesProjector(engine: string | undefined): boolean {
  return engineName(engine) === llamaEngine;
}

/**
 * The feature keys that decide which options are shown first: an image
 * model's own, a speech model's voice, and otherwise what the model's file
 * has.
 */
export function engineFeatures(engine: string | undefined, capabilities: string[] | undefined, fileFeatures: string[]): string[] {
  if (engine === imageEngine) return ["image"];
  if (engine === audioEngine) return capabilities?.includes("audio_speech") ? ["speech"] : [];
  return fileFeatures;
}

/** Values to offer while typing a text option, by option key: an audio model's voices for its default voice. */
export function optionSuggestions(voices: string[] | undefined): Record<string, string[]> {
  return voices && voices.length > 0 ? { "audio-voice-id": voices } : {};
}

/**
 * What the component fields start from, by role: the file in the models
 * directory, else the full path of one from somewhere else, else "".
 */
export function componentBase(slots: ComponentSlot[]): Record<string, string> {
  return Object.fromEntries(slots.map((slot) => [slot.role, slot.current || slot.path || ""]));
}

/** The components to send: only the roles whose file differs from what the cmd names. */
export function componentChanges(base: Record<string, string>, values: Record<string, string>): Record<string, string> {
  const changes: Record<string, string> = {};
  for (const role of Object.keys(base)) {
    const now = values[role] ?? "";
    if (now !== base[role]) changes[role] = now;
  }
  return changes;
}
