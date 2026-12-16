import { api } from "./client";

export type Count = { files: number; bytes: number };

export type BucketStats = {
  id: string;
  name: string;
  files: number;
  folders: number;
  bytes: number;
  trash: Count;
};

/** Mirrors server/internal/stats User, returned as {stats}. */
export type Stats = {
  buckets: { owned: number; shared: number };
  files: number;
  folders: number;
  bytes: number;
  trash: Count;
  uploaded: Count;
  uploadedLast30Days: Count;
  shares: { links: number; downloadedBytes: number };
  uploadLinks: { links: number; filesReceived: number };
  teams: { member: number; owned: number };
  apiKeys: number;
  webhooks: number;
  perBucket: BucketStats[];
};

export async function getStats(): Promise<Stats> {
  return (await api<{ stats: Stats }>("/stats")).stats;
}
