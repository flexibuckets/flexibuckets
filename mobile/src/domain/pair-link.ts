/** Parses the flexibuckets://pair?server=…&code=… link shown as a QR code in the web app. */
export function parsePairLink(url: string): { server: string; code: string } | null {
  const m = /^flexibuckets:\/\/pair\?(.*)$/i.exec(url.trim());
  if (!m) return null;
  const params = new URLSearchParams(m[1]);
  const server = params.get("server");
  const code = params.get("code");
  if (!server || !code) return null;
  return { server, code };
}
