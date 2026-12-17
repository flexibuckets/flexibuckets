export type ServerCheck =
  | { ok: true; origin: string; insecure: boolean }
  | { ok: false; error: string };

const HTTP_ERROR = "Use https:// for servers outside your home network";

function isHomeHost(host: string): boolean {
  if (host === "localhost" || host.endsWith(".local") || host.endsWith(".localhost")) return true;
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
  if (!m) return false;
  const [a, b] = [Number(m[1]), Number(m[2])];
  return a === 10 || a === 127 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31);
}

/** Validates what the user typed as the server address and reduces it to an origin. */
export function checkServerAddress(input: string): ServerCheck {
  const raw = input.trim();
  if (!raw) return { ok: false, error: "Enter your server address" };
  const withScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(raw) ? raw : `https://${raw}`;
  let url: URL;
  try {
    url = new URL(withScheme);
  } catch {
    return { ok: false, error: "That doesn't look like a server address" };
  }
  const scheme = url.protocol.replace(":", "");
  if (scheme !== "http" && scheme !== "https") {
    return { ok: false, error: "Use an http:// or https:// address" };
  }
  if (!url.hostname) return { ok: false, error: "That doesn't look like a server address" };
  if (scheme === "http") {
    if (!isHomeHost(url.hostname)) return { ok: false, error: HTTP_ERROR };
    return { ok: true, origin: `http://${url.host}`, insecure: true };
  }
  return { ok: true, origin: `https://${url.host}`, insecure: false };
}
