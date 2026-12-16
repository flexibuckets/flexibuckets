import { api } from "./client";

export type Bucket = {
  id: string;
  name: string;
  bucket: string;
  endpoint: string;
  region: string;
  provider?: string;
  accessKeyHint?: string;
  access: { role: "owner" | "team"; permission: string };
  team: { id: string; name: string } | null;
  createdAt?: string;
  updatedAt?: string;
};

export async function listBuckets(): Promise<Bucket[]> {
  return (await api<{ buckets: Bucket[] }>("/buckets")).buckets;
}
