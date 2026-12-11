import { apiUrl } from "./apiPath";

/** The aliases written under one model in the config, from /api/aliases. */
export interface ModelAliases {
  model: string;
  aliases: string[];
  /** Config file that defines the model; only sent when editing is on. */
  source?: string;
  editable: boolean;
  /** Why the aliases are read-only, when they are. */
  reason?: string;
}

/** Thrown for a rejected save; `conflict` means another model holds the alias. */
export class AliasError extends Error {
  constructor(
    message: string,
    public readonly status: number,
  ) {
    super(message);
  }
  get conflict(): boolean {
    return this.status === 409;
  }
}

// Mirrors aliasPattern in internal/configedit, so a bad name is caught before
// a save that would reload the server's configuration.
const ALIAS_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$/;

/** Returns why `alias` cannot be added, or "" when it can. */
export function aliasProblem(alias: string, modelId: string, current: string[]): string {
  if (alias === "") return "";
  if (!ALIAS_PATTERN.test(alias)) {
    return "Use letters, digits and . _ : / @ + -, starting with a letter or digit.";
  }
  if (alias === modelId) return "An alias cannot be the model's own ID.";
  if (current.includes(alias)) return "Already in the list.";
  return "";
}

// Model IDs may contain slashes (org/model); the server route takes the rest
// of the path, so each segment is encoded on its own.
function aliasPath(modelId: string): string {
  return apiUrl("/api/aliases/" + modelId.split("/").map(encodeURIComponent).join("/"));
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

export async function fetchAliases(modelId: string, signal?: AbortSignal): Promise<ModelAliases> {
  const response = await fetch(aliasPath(modelId), { signal });
  if (!response.ok) throw new AliasError(await errorMessage(response), response.status);
  return (await response.json()) as ModelAliases;
}

export async function saveAliases(modelId: string, aliases: string[], move = false): Promise<ModelAliases> {
  const response = await fetch(aliasPath(modelId), {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ aliases, move }),
  });
  if (!response.ok) throw new AliasError(await errorMessage(response), response.status);
  return (await response.json()) as ModelAliases;
}
