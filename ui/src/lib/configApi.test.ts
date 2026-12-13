import { describe, expect, it } from "vitest";
import { featuredOptions, groupOptions, optionChanges, optionChoices, optionProblem, type ModelOption } from "./configApi";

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
