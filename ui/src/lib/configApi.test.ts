import { describe, expect, it } from "vitest";
import {
  componentBase,
  componentChanges,
  featuredOptions,
  groupOptions,
  isOutsideProjector,
  optionsForEngine,
  optionChanges,
  optionChoices,
  optionProblem,
  projectorBase,
  projectorLabel,
  type ModelOption,
  type ProjectorChoice,
} from "./configApi";

const ctx: ModelOption = { key: "ctx-size", group: "Context and slots", label: "Context size", kind: "int", flags: ["--ctx-size", "-c"], min: 0, max: 4194304 };
const lazy: ModelOption = {
  key: "lazy-mode",
  group: "Memory",
  label: "Large tables (n-gram)",
  kind: "choice",
  flags: ["--lazy-mode"],
  choices: ["on", "auto", "off"],
  choice_labels: { on: "on: read from disk (SSD) on demand" },
  for: "ngram",
};
const layers: ModelOption = { key: "n-gpu-layers", group: "Memory", label: "GPU layers", kind: "int", flags: ["--n-gpu-layers"], min: 0, max: 9999, words: ["all", "auto"] };
const temp: ModelOption = { key: "temp", group: "Sampling defaults", label: "Temperature", kind: "float", flags: ["--temp"], min: 0, max: 5 };
const jinja: ModelOption = { key: "jinja", group: "Reasoning", label: "Model's chat template", kind: "switch", flags: ["--jinja"], off_flags: ["--no-jinja"] };
const all = [ctx, lazy, layers, temp, jinja];

describe("model options", () => {
  it("groups the catalog in its own order", () => {
    expect(groupOptions(all).map((g) => [g.group, g.options.map((o) => o.key)])).toEqual([
      ["Context and slots", ["ctx-size"]],
      ["Memory", ["lazy-mode", "n-gpu-layers"]],
      ["Sampling defaults", ["temp"]],
      ["Reasoning", ["jinja"]],
    ]);
  });

  it("puts forward the context size and what the file has", () => {
    expect(featuredOptions(all, ["ngram", "moe"]).map((o) => o.key)).toEqual(["ctx-size", "lazy-mode"]);
    expect(featuredOptions(all, []).map((o) => o.key)).toEqual(["ctx-size"]);
  });

  it("sends only what differs from the cmd, and \"\" for what was cleared", () => {
    const base = { "ctx-size": "65536", "lazy-mode": "on", jinja: "on" };
    expect(optionChanges(base, { ...base })).toEqual({});
    expect(optionChanges(base, { "ctx-size": " 32768 ", "lazy-mode": "", jinja: "on", temp: "0.7" })).toEqual({
      "ctx-size": "32768",
      "lazy-mode": "",
      temp: "0.7",
    });
    expect(optionChanges(base, {})).toEqual({ "ctx-size": "", "lazy-mode": "", jinja: "" });
  });

  it("lists a choice's values with what they do", () => {
    expect(optionChoices(lazy, "on")).toEqual([
      { value: "on", label: "on: read from disk (SSD) on demand" },
      { value: "auto", label: "auto" },
      { value: "off", label: "off" },
    ]);
    expect(optionChoices(jinja, "").map((c) => c.value)).toEqual(["on", "off"]);
    expect(optionChoices({ ...lazy, list: true }, "on,off").at(-1)).toEqual({ value: "on,off", label: "on,off" });
  });

  it("checks typed numbers", () => {
    expect(optionProblem(ctx, "65536")).toBe("");
    expect(optionProblem(ctx, "")).toBe("");
    expect(optionProblem(ctx, "64k")).toContain("whole number");
    expect(optionProblem(ctx, "1.5")).toContain("whole number");
    expect(optionProblem(ctx, "-1")).toContain("at least 0");
    expect(optionProblem(ctx, "99999999")).toContain("at most");
    expect(optionProblem(layers, "all")).toBe("");
    expect(optionProblem(layers, "most")).toContain("number");
    expect(optionProblem(temp, "0.7")).toBe("");
    expect(optionProblem(temp, "hot")).toContain("number");
    expect(optionProblem(lazy, "anything")).toBe("");
  });
});

describe("vision projectors", () => {
  const made: ProjectorChoice = { file: "qwen4/mmproj-F16.gguf", name: "Qwen4-35B-A3B", size: 899283200, fit: "yes" };
  const other: ProjectorChoice = { file: "mmproj-other.gguf", size: 1, fit: "maybe", note: "made for Qwen3.6-35B-A3B" };
  const wide: ProjectorChoice = { file: "gemma/mmproj-F16.gguf", size: 1, fit: "no", note: "made for a model 5376 wide, this one is 2048" };

  it("says how each file fits the model", () => {
    expect(projectorLabel(made)).toBe("qwen4/mmproj-F16.gguf (made for this model)");
    expect(projectorLabel(other)).toBe("mmproj-other.gguf (made for Qwen3.6-35B-A3B)");
    expect(projectorLabel({ ...other, note: undefined })).toBe("mmproj-other.gguf");
    expect(projectorLabel(wide)).toBe("gemma/mmproj-F16.gguf (does not fit: made for a model 5376 wide, this one is 2048)");
  });

  it("starts from the file in the models directory, else the path the cmd names", () => {
    expect(projectorBase("/opt/ai/models/qwen4/mmproj-F16.gguf", "qwen4/mmproj-F16.gguf")).toBe("qwen4/mmproj-F16.gguf");
    expect(projectorBase("/elsewhere/mmproj.gguf", "")).toBe("/elsewhere/mmproj.gguf");
    expect(projectorBase("", "")).toBe("");
  });

  it("tells a projector kept from elsewhere from one that can be picked", () => {
    expect(isOutsideProjector("/elsewhere/mmproj.gguf", [made, wide])).toBe(true);
    expect(isOutsideProjector("qwen4/mmproj-F16.gguf", [made, wide])).toBe(false);
    expect(isOutsideProjector("", [made])).toBe(false);
  });
});

describe("image models", () => {
  const steps: ModelOption = { key: "sd-steps", group: "Image defaults", label: "Steps", kind: "int", flags: ["--steps"], engine: "sd-server", for: "image" };
  const threads: ModelOption = { key: "sd-threads", group: "Image memory", label: "CPU threads", kind: "int", flags: ["--threads", "-t"], engine: "sd-server" };

  it("shows each server its own options", () => {
    const all = [ctx, lazy, steps, threads];
    expect(optionsForEngine(all, "sd-server").map((o) => o.key)).toEqual(["sd-steps", "sd-threads"]);
    expect(optionsForEngine(all, "llama-server").map((o) => o.key)).toEqual(["ctx-size", "lazy-mode"]);
    expect(optionsForEngine(all, undefined).map((o) => o.key)).toEqual(["ctx-size", "lazy-mode"]);
    expect(featuredOptions(optionsForEngine(all, "sd-server"), ["image"]).map((o) => o.key)).toEqual(["sd-steps"]);
  });

  it("sends only the files that were changed", () => {
    const base = componentBase([
      { role: "vae", label: "VAE", path: "/opt/models/img/vae.safetensors", current: "img/vae.safetensors" },
      { role: "llm", label: "Text encoder", path: "/elsewhere/encoder.gguf", current: "" },
      { role: "connectors", label: "Embeddings connectors", path: "", current: "" },
    ]);
    expect(base).toEqual({ vae: "img/vae.safetensors", llm: "/elsewhere/encoder.gguf", connectors: "" });
    expect(componentChanges(base, { ...base })).toEqual({});
    expect(componentChanges(base, { ...base, llm: "small.gguf", vae: "" })).toEqual({ llm: "small.gguf", vae: "" });
    expect(componentChanges(base, { vae: "img/vae.safetensors", llm: "/elsewhere/encoder.gguf" })).toEqual({});
  });
});
