import { describe, expect, it } from "vitest";
import {
  componentBase,
  componentChanges,
  engineFeatures,
  engineName,
  featuredOptions,
  groupOptions,
  isOutsideProjector,
  optionsForEngine,
  optionChanges,
  optionChoices,
  optionProblem,
  optionSuggestions,
  projectorBase,
  projectorLabel,
  savedNote,
  stopNote,
  takesProjector,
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

describe("audio models", () => {
  const voice: ModelOption = {
    key: "audio-voice-id",
    group: "Request defaults",
    label: "Default voice",
    kind: "text",
    flags: ["--voice-id"],
    pattern: "^[A-Za-z0-9_.()+-]{1,128}$",
    engine: "audiocpp_server",
    for: "speech",
  };
  const gain: ModelOption = { key: "audio-output-gain-db", group: "Speech output", label: "Output gain", kind: "float", flags: ["--output-gain-db"], min: -60, max: 60, engine: "audiocpp_server" };
  const steps: ModelOption = { key: "sd-steps", group: "Image defaults", label: "Steps", kind: "int", flags: ["--steps"], engine: "sd-server", for: "image" };
  const all = [ctx, lazy, steps, voice, gain];

  it("shows an audio model its own options and no other server's", () => {
    expect(optionsForEngine(all, "audiocpp_server").map((o) => o.key)).toEqual(["audio-voice-id", "audio-output-gain-db"]);
    expect(optionsForEngine(all, "llama-server").map((o) => o.key)).toEqual(["ctx-size", "lazy-mode"]);
    expect(optionsForEngine(all, "sd-server").map((o) => o.key)).toEqual(["sd-steps"]);
    expect(optionsForEngine(all, "vllm").map((o) => o.key)).toEqual(["ctx-size", "lazy-mode"]);
  });

  it("names the server and says which one takes a projector", () => {
    expect(engineName("audiocpp_server")).toBe("audiocpp_server");
    expect(engineName("sd-server")).toBe("sd-server");
    expect(engineName(undefined)).toBe("llama-server");
    expect(takesProjector("llama-server")).toBe(true);
    expect(takesProjector(undefined)).toBe(true);
    expect(takesProjector("audiocpp_server")).toBe(false);
    expect(takesProjector("sd-server")).toBe(false);
  });

  it("puts the voice forward for a model that speaks", () => {
    const options = optionsForEngine(all, "audiocpp_server");
    expect(featuredOptions(options, engineFeatures("audiocpp_server", ["audio_speech"], ["ngram"])).map((o) => o.key)).toEqual(["audio-voice-id"]);
    expect(featuredOptions(options, engineFeatures("audiocpp_server", ["audio_transcriptions"], []))).toEqual([]);
    expect(engineFeatures("sd-server", undefined, ["ngram"])).toEqual(["image"]);
    expect(engineFeatures("llama-server", ["vision"], ["ngram", "mtp"])).toEqual(["ngram", "mtp"]);
  });

  it("checks a typed name against its pattern", () => {
    expect(optionProblem(voice, "")).toBe("");
    expect(optionProblem(voice, " af_heart ")).toBe("");
    expect(optionProblem(voice, "af_heart(1)+af_bella(0.5)")).toBe("");
    expect(optionProblem(voice, "af heart")).toContain("Default voice is a name without spaces");
    expect(optionProblem(voice, "af_heart --voice-ref /etc/passwd")).not.toBe("");
    expect(optionProblem(gain, "-12.5")).toBe("");
    expect(optionProblem(gain, "loud")).toContain("must be a number");
  });

  it("offers the model's voices for its default voice", () => {
    expect(optionSuggestions(["af_heart", "af_bella"])).toEqual({ "audio-voice-id": ["af_heart", "af_bella"] });
    expect(optionSuggestions([])).toEqual({});
    expect(optionSuggestions(undefined)).toEqual({});
  });
});

describe("what a save stops", () => {
  it("says whether the model itself stops", () => {
    expect(stopNote("big", true, ["big"])).toContain("Saving stops it");
    expect(stopNote("big", true, [])).toBe("The model stays loaded: this change does not need a restart.");
    expect(stopNote("big", false, [])).toBe("");
  });

  it("names other models a save stops", () => {
    expect(stopNote("big", false, ["small", "tiny"])).toBe("Saving also stops small, tiny.");
    expect(stopNote("big", true, ["big", "small"])).toMatch(/Saving stops it.*Saving also stops small\./);
  });

  it("assumes the worst when the server cannot tell", () => {
    expect(stopNote("big", true, null)).toContain("Saving stops it");
    expect(stopNote("big", true, undefined)).toContain("Saving stops it");
    expect(stopNote("big", false, null)).toBe("");
  });

  it("reports the save the same way", () => {
    expect(savedNote("c.yaml", "big", true, [])).toBe("Saved to c.yaml. The model kept running.");
    expect(savedNote("c.yaml", "big", true, ["big"])).toContain("The model is stopped");
    expect(savedNote("c.yaml", "big", true, null)).toContain("The model is stopped");
    expect(savedNote("c.yaml", "big", false, ["big"])).toBe("Saved to c.yaml. It applies the next time the model is loaded.");
  });
});
