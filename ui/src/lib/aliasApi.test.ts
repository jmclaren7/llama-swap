import { afterEach, describe, expect, it, vi } from "vitest";
import { AliasError, aliasProblem, fetchAliases, saveAliases } from "./aliasApi";

afterEach(() => vi.unstubAllGlobals());

describe("aliasProblem", () => {
  it("accepts names the server accepts", () => {
    for (const ok of ["fast", "org/Model-GGUF", "qwen3.6-27b", "a:b", "user@x", "a+b", "A_1"]) {
      expect(aliasProblem(ok, "model", [])).toBe("");
    }
  });

  it("says nothing about an empty input", () => {
    expect(aliasProblem("", "model", [])).toBe("");
  });

  it("rejects names the server rejects", () => {
    for (const bad of ["two words", 'a"b', "-lead", "/lead", "a#b", "x".repeat(129)]) {
      expect(aliasProblem(bad, "model", [])).not.toBe("");
    }
  });

  it("rejects the model's own ID and duplicates", () => {
    expect(aliasProblem("model", "model", [])).toContain("own ID");
    expect(aliasProblem("fast", "model", ["fast"])).toContain("Already");
  });
});

describe("alias requests", () => {
  it("encodes each segment of a model ID with slashes", async () => {
    const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ model: "o/m x", aliases: [], editable: true })));
    vi.stubGlobal("fetch", fetchMock);
    await fetchAliases("o/m x");
    expect(fetchMock.mock.calls[0][0]).toBe("/api/aliases/o/m%20x");
  });

  it("sends the list and the move flag", async () => {
    const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ model: "m", aliases: ["a"], editable: true })));
    vi.stubGlobal("fetch", fetchMock);
    const got = await saveAliases("m", ["a"], true);
    expect(got.aliases).toEqual(["a"]);
    const init = fetchMock.mock.calls[0][1] as RequestInit;
    expect(init.method).toBe("PUT");
    expect(JSON.parse(init.body as string)).toEqual({ aliases: ["a"], move: true });
  });

  it("reports the server's message and marks a conflict", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify({ error: { message: 'alias in use: "a" belongs to model "b"' } }), { status: 409 })),
    );
    const err = await saveAliases("m", ["a"]).catch((e) => e);
    expect(err).toBeInstanceOf(AliasError);
    expect(err.conflict).toBe(true);
    expect(err.message).toContain('belongs to model "b"');
  });

  it("falls back to the status when the body is not JSON", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("nope", { status: 500 })));
    const err = await fetchAliases("m").catch((e) => e);
    expect(err.message).toBe("HTTP 500");
    expect(err.conflict).toBe(false);
  });
});
