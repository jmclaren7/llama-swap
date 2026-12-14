import { describe, expect, it } from "vitest";
import { buildName, engineJobPercent, isEngineJobActive, variantState, type EngineJob, type EnginesStatus } from "./enginesApi";

const job: EngineJob = { variant: "vulkan", label: "Vulkan", build: "b12977", state: "downloading", bytes_done: 50, bytes_total: 200 };

describe("engine installs", () => {
  it("names a build by its version when it has one", () => {
    expect(buildName({ build: "b12977", version: "v1.1.1" })).toBe("v1.1.1 (b12977)");
    expect(buildName({ build: "b13269" })).toBe("b13269");
  });

  it("follows an install", () => {
    expect(engineJobPercent(job)).toBe(25);
    expect(engineJobPercent({ ...job, bytes_total: 0 })).toBe(0);
    expect(engineJobPercent({ ...job, state: "done", bytes_done: 0 })).toBe(100);
    expect(isEngineJobActive(job)).toBe(true);
    expect(isEngineJobActive({ ...job, state: "testing" })).toBe(true);
    expect(isEngineJobActive({ ...job, state: "failed" })).toBe(false);
    expect(isEngineJobActive(undefined)).toBe(false);
  });

  it("tells an update from a build that is there or older", () => {
    const status: EnginesStatus = {
      enabled: true,
      installed: [
        {
          variant: "vulkan",
          label: "Vulkan",
          server: "/e/llama.cpp/vulkan/current/llama-server",
          used_by: [],
          builds: [
            { build: "b13000", installed: "", current: false },
            { build: "b9999", installed: "", current: true },
          ],
        },
      ],
    };
    expect(variantState(status, "cpu", "b13000")).toBe("new");
    expect(variantState(status, "vulkan", "b13000")).toBe("installed");
    expect(variantState(status, "vulkan", "b12977")).toBe("update");
    expect(variantState(status, "vulkan", "b9000")).toBe("older");
  });
});
