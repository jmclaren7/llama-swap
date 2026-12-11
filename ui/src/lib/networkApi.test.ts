import { afterEach, describe, expect, it, vi } from "vitest";
import {
  addressLabel,
  fetchNetwork,
  keyExpiryNotice,
  openAIBaseUrl,
  tailscaleSummary,
  type NetworkAddress,
  type TailscaleStatus,
} from "./networkApi";

afterEach(() => vi.unstubAllGlobals());

function ts(over: Partial<TailscaleStatus>): TailscaleStatus {
  return { installed: true, ips: [], online: false, peers: 0, peers_online: 0, health: [], ...over };
}

describe("addresses", () => {
  const address: NetworkAddress = { kind: "tailscale_name", host: "box.example.ts.net", url: "http://box.example.ts.net:8080" };

  it("labels each kind", () => {
    expect(addressLabel(address)).toBe("Tailscale name");
    expect(addressLabel({ ...address, kind: "loopback" })).toBe("This machine only");
  });

  it("appends /v1 for the OpenAI base URL", () => {
    expect(openAIBaseUrl(address)).toBe("http://box.example.ts.net:8080/v1");
    expect(openAIBaseUrl({ ...address, url: "https://[fd7a::5]:8443" })).toBe("https://[fd7a::5]:8443/v1");
  });
});

describe("tailscaleSummary", () => {
  it("covers the states a host can be in", () => {
    expect(tailscaleSummary(ts({ installed: false }))).toEqual({ tone: "off", text: "Not installed" });
    expect(tailscaleSummary(ts({ error: "failed to connect" }))).toEqual({ tone: "warn", text: "Not responding" });
    expect(tailscaleSummary(ts({ state: "Running", online: true }))).toEqual({ tone: "ok", text: "Connected" });
    expect(tailscaleSummary(ts({ state: "Running" }))).toEqual({ tone: "warn", text: "Running, but offline" });
    expect(tailscaleSummary(ts({ state: "Stopped" }))).toEqual({ tone: "off", text: "Stopped" });
    expect(tailscaleSummary(ts({ state: "NeedsLogin" }))).toEqual({ tone: "warn", text: "Signed out" });
    expect(tailscaleSummary(ts({ state: "SomethingNew" }))).toEqual({ tone: "warn", text: "SomethingNew" });
  });
});

describe("keyExpiryNotice", () => {
  const now = new Date("2026-12-11T12:00:00Z");

  it("is silent without an expiry", () => {
    expect(keyExpiryNotice(undefined, now)).toBeNull();
    expect(keyExpiryNotice("not a date", now)).toBeNull();
  });

  it("warns inside the last two weeks only", () => {
    expect(keyExpiryNotice("2027-03-01T12:00:00Z", now)).toEqual({ text: "Expires in 80 days", warn: false });
    expect(keyExpiryNotice("2026-12-26T12:00:00Z", now)).toEqual({ text: "Expires in 15 days", warn: false });
    expect(keyExpiryNotice("2026-12-25T12:00:00Z", now)).toEqual({ text: "Expires in 14 days", warn: true });
    expect(keyExpiryNotice("2026-12-12T13:00:00Z", now)).toEqual({ text: "Expires in 1 day", warn: true });
    expect(keyExpiryNotice("2026-12-11T18:00:00Z", now)).toEqual({ text: "Expires today", warn: true });
  });

  it("reports an expired key", () => {
    expect(keyExpiryNotice("2026-12-11T06:00:00Z", now)).toEqual({ text: "Expired today", warn: true });
    expect(keyExpiryNotice("2026-12-08T12:00:00Z", now)).toEqual({ text: "Expired 3 days ago", warn: true });
  });
});

describe("fetchNetwork", () => {
  it("returns the body on success and throws on an error status", async () => {
    const body = { hostname: "box", listen: ":8080", tls: false, addresses: [], tailscale: ts({}) };
    const fetchMock = vi.fn(async (_url: string) => new Response(JSON.stringify(body), { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);
    expect(await fetchNetwork()).toEqual(body);
    expect(fetchMock.mock.calls[0][0]).toBe("/api/network");

    vi.stubGlobal("fetch", vi.fn(async (_url: string) => new Response("no", { status: 503 })));
    await expect(fetchNetwork()).rejects.toThrow("503");
  });
});
