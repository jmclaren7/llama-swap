import { apiUrl } from "./apiPath";

export type AddressKind = "tailscale_name" | "tailscale" | "lan" | "configured" | "loopback";

export interface NetworkAddress {
  kind: AddressKind;
  host: string;
  interface?: string;
  url: string;
}

export interface TailscaleStatus {
  installed: boolean;
  error?: string;
  state?: string;
  version?: string;
  hostname?: string;
  dns_name?: string;
  magic_dns_suffix?: string;
  ips: string[];
  online: boolean;
  key_expiry?: string;
  exit_node?: string;
  peers: number;
  peers_online: number;
  health: string[];
}

export interface NetworkInfo {
  hostname: string;
  listen: string;
  tls: boolean;
  addresses: NetworkAddress[];
  tailscale: TailscaleStatus;
}

export async function fetchNetwork(): Promise<NetworkInfo> {
  const response = await fetch(apiUrl("/api/network"));
  if (!response.ok) {
    throw new Error(`Failed to fetch network information: ${response.status}`);
  }
  return (await response.json()) as NetworkInfo;
}

const addressLabels: Record<AddressKind, string> = {
  tailscale_name: "Tailscale name",
  tailscale: "Tailscale address",
  lan: "Network address",
  configured: "Configured address",
  loopback: "This machine only",
};

export function addressLabel(address: NetworkAddress): string {
  return addressLabels[address.kind] ?? address.kind;
}

/** The base URL OpenAI-compatible clients are configured with. */
export function openAIBaseUrl(address: NetworkAddress): string {
  return `${address.url}/v1`;
}

export type Tone = "ok" | "warn" | "off";

export interface TailscaleSummary {
  tone: Tone;
  text: string;
}

export function tailscaleSummary(ts: TailscaleStatus): TailscaleSummary {
  if (!ts.installed) return { tone: "off", text: "Not installed" };
  if (ts.error) return { tone: "warn", text: "Not responding" };
  switch (ts.state) {
    case "Running":
      return ts.online ? { tone: "ok", text: "Connected" } : { tone: "warn", text: "Running, but offline" };
    case "Stopped":
      return { tone: "off", text: "Stopped" };
    case "NeedsLogin":
      return { tone: "warn", text: "Signed out" };
    case "NeedsMachineAuth":
      return { tone: "warn", text: "Waiting for approval" };
    case "Starting":
      return { tone: "warn", text: "Starting" };
    default:
      return { tone: "warn", text: ts.state || "Unknown" };
  }
}

const dayMs = 24 * 60 * 60 * 1000;
const expiryWarningDays = 14;

function days(count: number): string {
  return count === 1 ? "1 day" : `${count} days`;
}

/**
 * Says when the device's Tailscale key expires. An expired key drops the
 * device off the tailnet until someone signs in again, so the last two
 * weeks are flagged. Returns null when the status carries no expiry, which
 * is the case when key expiry is disabled for the device.
 */
export function keyExpiryNotice(expiry: string | undefined, now: Date): { text: string; warn: boolean } | null {
  if (!expiry) return null;
  const at = new Date(expiry).getTime();
  if (Number.isNaN(at)) return null;
  const left = at - now.getTime();
  if (left <= 0) {
    const ago = Math.floor(-left / dayMs);
    return { text: ago === 0 ? "Expired today" : `Expired ${days(ago)} ago`, warn: true };
  }
  const remaining = Math.floor(left / dayMs);
  if (remaining === 0) return { text: "Expires today", warn: true };
  return { text: `Expires in ${days(remaining)}`, warn: remaining <= expiryWarningDays };
}
