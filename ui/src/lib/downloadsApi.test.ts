import { afterEach, describe, expect, it, vi } from "vitest";
import {
  absolutePath,
  addModel,
  canAddFile,
  capacityHint,
  deleteFile,
  draftModel,
  DownloadError,
  formatBytes,
  groupStatus,
  jobPercent,
  jobSummary,
  lookupRepo,
  startDownload,
  type DownloadJob,
  type DownloadsStatus,
  type LocalFile,
  type RepoGroup,
} from "./downloadsApi";

afterEach(() => vi.unstubAllGlobals());

function job(over: Partial<DownloadJob>): DownloadJob {
  return {
    id: "1",
    repo: "acme/models",
    commit: "abc",
    name: "model-Q8_0",
    state: "downloading",
    files: [{ path: "model-Q8_0.gguf", dest: "model-Q8_0.gguf", size: 1000, done: 0 }],
    bytes_done: 0,
    bytes_total: 1000,
    bytes_per_sec: 0,
    created: "2026-01-01T00:00:00Z",
    ...over,
  };
}

function status(over: Partial<DownloadsStatus>): DownloadsStatus {
  return { enabled: true, dir: "/models", has_token: false, jobs: [], files: [], ...over };
}

describe("formatBytes", () => {
  it("uses binary units", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(1536)).toBe("1.50 KiB");
    expect(formatBytes(22 * 1024 ** 3)).toBe("22.0 GiB");
    expect(formatBytes(396705472)).toBe("378 MiB");
    expect(formatBytes(-1)).toBe("unknown");
  });
});

describe("job display", () => {
  it("never shows 100% before the checksum passed", () => {
    expect(jobPercent(job({ bytes_done: 1000 }))).toBe(99);
    expect(jobPercent(job({ bytes_done: 1000, state: "done" }))).toBe(100);
    expect(jobPercent(job({ bytes_done: 250 }))).toBe(25);
    expect(jobPercent(job({ bytes_total: 0 }))).toBe(0);
  });

  it("gives speed and time left while downloading", () => {
    const gib = 1024 ** 3;
    const summary = jobSummary(job({ bytes_done: 2 * gib, bytes_total: 20 * gib, bytes_per_sec: 100 * 1024 ** 2 }));
    expect(summary).toBe("2.00 GiB of 20.0 GiB · 100 MiB/s · 3 min left");
    expect(jobSummary(job({ bytes_done: 10, bytes_per_sec: 0 }))).toBe("10 B of 1000 B");
  });

  it("says what a cancelled or failed job left behind", () => {
    expect(jobSummary(job({ state: "cancelled", bytes_done: 500 }))).toContain("continues from there");
    expect(jobSummary(job({ state: "failed", error: "the checksum does not match" }))).toBe("the checksum does not match");
    expect(jobSummary(job({ state: "queued" }))).toContain("Waiting");
  });
});

describe("groupStatus", () => {
  const split: RepoGroup = {
    name: "q8/model-Q8_0.gguf",
    kind: "model",
    size: 2000,
    files: ["q8/model-Q8_0-00001-of-00002.gguf", "q8/model-Q8_0-00002-of-00002.gguf"],
  };
  const file = (path: string, partial = false) => ({ path, size: 1, modified: "", partial, used_by: [] });

  it("is downloaded only when every part is there under the chosen folder", () => {
    const flat = status({ files: [file("model-Q8_0-00001-of-00002.gguf"), file("model-Q8_0-00002-of-00002.gguf")] });
    expect(groupStatus(split, "", flat)).toBe("downloaded");
    expect(groupStatus(split, "vision", flat)).toBe("available");

    const half = status({ files: [file("model-Q8_0-00001-of-00002.gguf"), file("model-Q8_0-00002-of-00002.gguf.part", true)] });
    expect(groupStatus(split, "", half)).toBe("available");

    const nested = status({ files: [file("a/b/model-Q8_0-00001-of-00002.gguf"), file("a/b/model-Q8_0-00002-of-00002.gguf")] });
    expect(groupStatus(split, "/a/b/", nested)).toBe("downloaded");
  });

  it("is active while a job is writing it", () => {
    const dests = [{ path: split.files[0], dest: "model-Q8_0-00001-of-00002.gguf", size: 1, done: 0 }];
    expect(groupStatus(split, "", status({ jobs: [job({ state: "queued", files: dests })] }))).toBe("active");
    expect(groupStatus(split, "", status({ jobs: [job({ state: "failed", files: dests })] }))).toBe("available");
  });
});

describe("absolutePath", () => {
  it("joins with the separator the directory uses", () => {
    expect(absolutePath("/opt/ai/models", "sub/a.gguf")).toBe("/opt/ai/models/sub/a.gguf");
    expect(absolutePath("/opt/ai/models/", "a.gguf")).toBe("/opt/ai/models/a.gguf");
    expect(absolutePath("C:\\models", "sub/a.gguf")).toBe("C:\\models\\sub\\a.gguf");
  });
});

describe("download requests", () => {
  it("sends the pinned commit and the folder", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(job({ state: "queued" })), { status: 202 }));
    vi.stubGlobal("fetch", fetchMock);

    await startDownload("acme/models", "abc", ["model-Q8_0.gguf"], "vision");

    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/downloads");
    expect(init.method).toBe("POST");
    expect(JSON.parse(init.body)).toEqual({ repo: "acme/models", revision: "abc", files: ["model-Q8_0.gguf"], subdir: "vision" });
  });

  it("encodes a pasted link and a nested file path", async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(new Response("{}", { status: 200 })));
    vi.stubGlobal("fetch", fetchMock);

    await lookupRepo("https://huggingface.co/acme/models?x=1");
    expect(fetchMock.mock.calls[0][0]).toBe("/api/downloads/repo?repo=https%3A%2F%2Fhuggingface.co%2Facme%2Fmodels%3Fx%3D1");

    await deleteFile("sub dir/a#1.gguf", true);
    expect(fetchMock.mock.calls[1][0]).toBe("/api/downloads/files/sub%20dir/a%231.gguf?force=true");
    expect(fetchMock.mock.calls[1][1].method).toBe("DELETE");
  });

  it("surfaces the server's reason for a refusal", async () => {
    const body = JSON.stringify({ error: "not enough disk space: model needs 20.0 GiB" });
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(body, { status: 507 })));

    const failure = await startDownload("acme/models", "abc", ["m.gguf"], "").catch((e) => e);
    expect(failure).toBeInstanceOf(DownloadError);
    expect(failure.status).toBe(507);
    expect(failure.message).toContain("not enough disk space");
  });
});

describe("adding a file as a model", () => {
  function file(path: string, over: Partial<LocalFile> = {}): LocalFile {
    return { path, size: 1, modified: "2026-01-01T00:00:00Z", used_by: [], ...over };
  }

  it("offers finished model files by their first part, used or not", () => {
    expect(canAddFile(file("model-Q8_0.gguf"))).toBe(true);
    expect(canAddFile(file("sub/Model-00001-of-00002.GGUF"))).toBe(true);
    expect(canAddFile(file("model-00002-of-00002.gguf"))).toBe(false);
    expect(canAddFile(file("model.gguf", { used_by: ["a"] }))).toBe(true);
    expect(canAddFile(file("vision.gguf", { info: { kind: "projector" } }))).toBe(false);
    expect(canAddFile(file("model.gguf.part", { partial: true }))).toBe(false);
    expect(canAddFile(file("model.gguf", { busy: true }))).toBe(false);
    expect(canAddFile(file("mmproj-F16.gguf"))).toBe(false);
    expect(canAddFile(file("README.md"))).toBe(false);
  });

  it("says where a capacity value came from", () => {
    const estimated = { pool: "gtt", value: 63400, copied: 52500, estimate: 63400 };
    expect(capacityHint(estimated, 63400, "q6")).toContain("Estimated: q6 declares 52500");
    expect(capacityHint(estimated, 52500, "q6")).toContain("Copied from q6");
    expect(capacityHint(estimated, 70000, "q6")).toBe("The estimate was 63400; q6 declares 52500.");
    expect(capacityHint({ pool: "gtt", value: 500, copied: 500 }, 600, "q6")).toBe("q6 declares 500.");
    // A model that is not a copy has nothing to compare with.
    expect(capacityHint({ pool: "gtt", value: 1100, copied: 0, estimate: 1100 }, 1100, "")).toContain("Estimated from the file size.");
    expect(capacityHint({ pool: "gtt", value: 1100, copied: 0, estimate: 1100 }, 900, "")).toBe("The estimate from the file size was 1100.");
    expect(capacityHint({ pool: "gtt", value: 0, copied: 0 }, 0, "")).toContain("0 when it does not use it");
  });

  it("drafts and adds with the same body", async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(new Response(JSON.stringify({ id: "new" }), { status: 200 })));
    vi.stubGlobal("fetch", fetchMock);
    const request = { file: "model.gguf", from: "old", id: "new", capacities: { gtt: 5 } };

    expect((await draftModel(request)).id).toBe("new");
    await addModel(request);
    expect(fetchMock.mock.calls.map((call) => call[0])).toEqual(["/api/config/models/draft", "/api/config/models"]);
    for (const [, init] of fetchMock.mock.calls) {
      expect(init.method).toBe("POST");
      expect(JSON.parse(init.body)).toEqual(request);
    }
  });

  it("surfaces why a model was refused", async () => {
    const body = JSON.stringify({ error: { message: 'model ID in use: "new" is already a model' } });
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(body, { status: 409 })));
    await expect(addModel({ file: "model.gguf" })).rejects.toThrow("already a model");
  });
});
