/**
 * Only same-site paths: a single leading "/", never "//host", "/\host" or a scheme.
 * Control characters are refused because browsers strip tabs and newlines inside URLs.
 */
export function safeNext(raw: unknown): string {
  if (typeof raw !== "string") return "/";
  if (!raw.startsWith("/") || raw.startsWith("//") || raw.startsWith("/\\")) return "/";
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(raw)) return "/";
  const firstSlash = raw.indexOf("/");
  if (raw.slice(0, firstSlash).includes(":")) return "/";
  return raw;
}
