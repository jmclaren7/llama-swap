import { describe, it, expect } from "vitest";
import {
  badgeClass,
  capabilityBadgeClass,
  capabilityLabels,
  fileBadges,
  formatContextLength,
  knownCapabilities,
  listCapabilityBadges,
} from "./capabilities";
import type { Model } from "./types";

describe("formatContextLength", () => {
  it("returns empty for zero or negative", () => {
    expect(formatContextLength(0)).toBe("");
    expect(formatContextLength(-1)).toBe("");
  });

  it("passes small values through as-is", () => {
    expect(formatContextLength(512)).toBe("512");
    expect(formatContextLength(999)).toBe("999");
  });

  it("formats thousands with a K suffix", () => {
    expect(formatContextLength(1000)).toBe("1K");
    expect(formatContextLength(8192)).toBe("8K");
    expect(formatContextLength(128000)).toBe("128K");
    expect(formatContextLength(200000)).toBe("200K");
  });

  it("rounds non-round thousands to the nearest K", () => {
    expect(formatContextLength(32500)).toBe("33K");
    expect(formatContextLength(130999)).toBe("131K");
  });

  it("shows sizes set in binary units the way they were set", () => {
    expect(formatContextLength(8192)).toBe("8K");
    expect(formatContextLength(32768)).toBe("32K");
    expect(formatContextLength(65536)).toBe("64K");
    expect(formatContextLength(131072)).toBe("128K");
    expect(formatContextLength(262144)).toBe("256K");
    expect(formatContextLength(1048576)).toBe("1M");
    expect(formatContextLength(128000)).toBe("128K");
  });

  it("formats whole millions with an M suffix", () => {
    expect(formatContextLength(1_000_000)).toBe("1M");
    expect(formatContextLength(10_000_000)).toBe("10M");
  });

  it("formats fractional millions with one decimal", () => {
    expect(formatContextLength(1_500_000)).toBe("1.5M");
    expect(formatContextLength(1_050_000)).toBe("1.1M");
  });
});

describe("listCapabilityBadges", () => {
  const base: Pick<Model, "capabilities" | "context_length"> = {};

  it("returns nothing when no context and no capabilities", () => {
    expect(listCapabilityBadges({ ...base })).toEqual([]);
  });

  it("puts the context badge last (rightmost)", () => {
    const badges = listCapabilityBadges({
      capabilities: { vision: true },
      context_length: 128000,
    });
    expect(badges[badges.length - 1]).toEqual({ key: "context", label: "128K" });
  });

  it("lists capabilities in the canonical label order", () => {
    const badges = listCapabilityBadges({
      capabilities: {
        function_calling: true,
        vision: true,
        reranker: true,
        audio_speech: true,
      },
    });
    expect(badges.map((b) => b.key)).toEqual([
      "vision",
      "audio_speech",
      "function_calling",
      "reranker",
    ]);
  });

  it("uses the full Details-tab labels", () => {
    const badges = listCapabilityBadges({
      capabilities: { function_calling: true, image_generation: true },
    });
    expect(badges).toContainEqual({ key: "function_calling", label: "Function Calling" });
    expect(badges).toContainEqual({ key: "image_generation", label: "Image Gen" });
  });

  it("ignores falsey capabilities", () => {
    const badges = listCapabilityBadges({
      capabilities: { vision: false, function_calling: true },
    });
    expect(badges.map((b) => b.key)).toEqual(["function_calling"]);
  });

  it("surfaces all reported capabilities, not a curated subset", () => {
    const badges = listCapabilityBadges({
      capabilities: { reranker: true, audio_speech: true, image_to_image: true },
    });
    expect(badges.map((b) => b.key)).toEqual(["audio_speech", "image_to_image", "reranker"]);
  });

  it("omits the context badge when context_length is missing or zero", () => {
    expect(listCapabilityBadges({ capabilities: { vision: true } })).toEqual([
      { key: "vision", label: "Vision" },
    ]);
    expect(
      listCapabilityBadges({ context_length: 0, capabilities: { vision: true } }).map((b) => b.key),
    ).toEqual(["vision"]);
  });

  it("keeps the canonical labels map covering all known keys", () => {
    for (const key of [
      "vision",
      "audio_transcriptions",
      "audio_speech",
      "image_generation",
      "image_to_image",
      "function_calling",
      "reranker",
      "decisions",
    ]) {
      expect(capabilityLabels[key]).toBeTruthy();
    }
  });

  it("gives every surfaced badge key a pastel color class", () => {
    const badges = listCapabilityBadges({
      context_length: 128000,
      capabilities: {
        vision: true,
        audio_transcriptions: true,
        audio_speech: true,
        image_generation: true,
        image_to_image: true,
        function_calling: true,
        reranker: true,
      },
    });
    // 7 capabilities + context
    expect(badges.length).toBe(8);
    for (const badge of badges) {
      expect(capabilityBadgeClass[badge.key], `missing color for ${badge.key}`).toBeTruthy();
    }
  });

  it("shows Decisions after the other capabilities and before context", () => {
    const badges = listCapabilityBadges({
      context_length: 16000,
      capabilities: { decisions: true, vision: true },
    });
    expect(badges).toEqual([
      { key: "vision", label: "Vision" },
      { key: "decisions", label: "Decisions" },
      { key: "context", label: "16K" },
    ]);
    expect(capabilityBadgeClass.decisions).toBeTruthy();
  });
});

describe("badges from the model's file and cmd", () => {
  const qwen4: Pick<Model, "capabilities" | "context_length" | "info"> = {
    info: {
      path: "/models/Qwen4-35B-A3B-UD-Q6_K.gguf",
      context: 65536,
      capabilities: ["vision"],
      features: [
        { key: "backend", label: "ROCm" },
        { key: "moe", label: "MoE", detail: "Mixture of experts: 256 experts" },
        { key: "mtp", label: "MTP", off: true, detail: "The file has a head" },
        { key: "ngram", label: "N-gram on SSD" },
      ],
    },
  };

  it("shows what the cmd turns on before the server has reported anything", () => {
    const badges = listCapabilityBadges(qwen4);
    expect(badges.map((b) => b.label)).toEqual(["Vision", "ROCm", "MoE", "N-gram on SSD", "64K"]);
    expect(badges[0].title).toContain("confirms it when the model is loaded");
    expect(badges[2].title).toBe("Mixture of experts: 256 experts");
    expect(badges[4].title).toContain("--ctx-size");
  });

  it("prefers what the server reported", () => {
    const badges = listCapabilityBadges({ ...qwen4, capabilities: { vision: true }, context_length: 32768 });
    expect(badges[0]).toEqual({ key: "vision", label: "Vision" });
    expect(badges[badges.length - 1]).toEqual({ key: "context", label: "32K" });
  });

  it("adds unused features, muted, only when asked for all", () => {
    const badges = listCapabilityBadges(qwen4, { all: true });
    const mtp = badges.find((b) => b.key === "mtp");
    expect(mtp).toMatchObject({ label: "MTP off", muted: true });
    expect(badgeClass(mtp!)).toContain("border-dashed");
    expect(badgeClass(badges.find((b) => b.key === "moe")!)).toBe(capabilityBadgeClass.moe);
  });

  it("merges reported and expected capabilities", () => {
    expect(knownCapabilities({ capabilities: { function_calling: true, vision: false }, info: { capabilities: ["embeddings"] } })).toEqual({
      function_calling: true,
      embeddings: true,
    });
    expect(knownCapabilities({})).toEqual({});
  });

  it("has a color for every feature key the server sends", () => {
    const keys = ["moe", "cpu_moe", "mtp", "ngram", "spec", "draft", "backend", "slots", "kv", "lora"];
    const image = ["steps", "residency", "offload"];
    const audio = ["family", "task", "voice", "streaming", "audio_in"];
    for (const key of [...keys, ...image, ...audio]) {
      expect(capabilityBadgeClass[key], key).toBeTruthy();
    }
  });
});

describe("fileBadges", () => {
  it("describes a model file", () => {
    const badges = fileBadges({
      kind: "model",
      size_label: "35B-A3B",
      quant: "UD-Q6_K_XL",
      train_context: 1048576,
      features: [
        { key: "moe", label: "MoE" },
        { key: "mtp", label: "MTP head" },
        { key: "ngram", label: "N-gram table" },
      ],
    });
    expect(badges.map((b) => b.label)).toEqual(["35B-A3B", "UD-Q6_K_XL", "MoE", "MTP head", "N-gram table", "1M"]);
    expect(new Set(badges.map((b) => b.key)).size).toBe(badges.length);
  });

  it("names projectors and embedding models", () => {
    expect(fileBadges({ kind: "projector" })[0].label).toBe("Vision projector");
    expect(fileBadges({ kind: "embedding", quant: "F16" }).map((b) => b.label)).toEqual(["Embeddings", "F16"]);
    expect(fileBadges(undefined)).toEqual([]);
  });
});

describe("image model badges", () => {
  it("calls a diffusion file what it is", () => {
    expect(fileBadges({ kind: "diffusion", architecture: "hyvid", quant: "UD-Q4_K_XL" }).map((b) => b.label)).toEqual(["Diffusion model", "UD-Q4_K_XL"]);
  });

  it("lists an image model's capabilities and features", () => {
    const badges = listCapabilityBadges({
      capabilities: { image_generation: true, image_to_image: true },
      info: {
        engine: "sd-server",
        capabilities: ["image_generation"],
        features: [
          { key: "backend", label: "Vulkan" },
          { key: "steps", label: "6 steps" },
        ],
      },
    });
    expect(badges.map((b) => b.label)).toEqual(["Image Gen", "Img→Img", "Vulkan", "6 steps"]);
    expect(badges.every((b) => badgeClass(b) !== "")).toBe(true);
  });
});

describe("audio model badges", () => {
  it("calls an audio.cpp file what it is, with its family", () => {
    const badges = fileBadges({ kind: "audio", architecture: "audiocpp", family: "kokoro_tts", quant: "Q8_0" });
    expect(badges.map((b) => b.label)).toEqual(["audio.cpp model", "kokoro_tts", "Q8_0"]);
    expect(badges.slice(0, 2).every((b) => badgeClass(b) !== "")).toBe(true);
    expect(fileBadges({ kind: "audio" }).map((b) => b.label)).toEqual(["audio.cpp model"]);
  });

  it("tells a projector that hears from one that sees", () => {
    expect(fileBadges({ kind: "projector", audio: true })[0]).toMatchObject({ key: "audio_in", label: "Audio projector" });
    expect(fileBadges({ kind: "projector", audio: true, vision: true })[0]).toMatchObject({ key: "vision", label: "Vision and audio projector" });
    expect(fileBadges({ kind: "projector", vision: true })[0].label).toBe("Vision projector");
    expect(fileBadges({ kind: "projector" })[0].label).toBe("Vision projector");
  });

  it("lists a speech model's capability and features", () => {
    const badges = listCapabilityBadges({
      info: {
        engine: "audiocpp_server",
        capabilities: ["audio_speech"],
        features: [
          { key: "backend", label: "Vulkan" },
          { key: "family", label: "kokoro_tts" },
          { key: "voice", label: "Voice af_heart" },
        ],
      },
    });
    expect(badges.map((b) => b.label)).toEqual(["Speech", "Vulkan", "kokoro_tts", "Voice af_heart"]);
    expect(badges.every((b) => badgeClass(b) !== "")).toBe(true);
  });

  it("shows audio input on a chat model whose projector hears", () => {
    const badges = listCapabilityBadges({
      info: { engine: "llama-server", context: 8192, features: [{ key: "audio_in", label: "Audio input" }] },
    });
    expect(badges.map((b) => b.label)).toEqual(["Audio input", "8K"]);
  });
});
