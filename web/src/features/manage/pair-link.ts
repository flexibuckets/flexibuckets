/** Deep link the phone app parses when scanning the pairing QR code. */
export const pairLink = (origin: string, code: string): string =>
  `flexibuckets://pair?server=${encodeURIComponent(origin)}&code=${encodeURIComponent(code)}`;
