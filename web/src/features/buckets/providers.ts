import type { S3Provider } from "@/api/buckets";

export type ProviderOption = {
  value: S3Provider | "";
  label: string;
  endpointHint: string;
  regionHint: string;
};

/** The generic option comes first; it is the default and sends no provider. */
export const PROVIDERS: ProviderOption[] = [
  { value: "", label: "Other S3-compatible", endpointHint: "s3.example.com", regionHint: "auto" },
  { value: "CLOUDFLARE", label: "Cloudflare R2", endpointHint: "<account-id>.r2.cloudflarestorage.com", regionHint: "auto" },
  { value: "BACKBLAZE", label: "Backblaze B2", endpointHint: "s3.us-west-004.backblazeb2.com", regionHint: "us-west-004" },
  { value: "WASABI", label: "Wasabi", endpointHint: "s3.us-east-1.wasabisys.com", regionHint: "us-east-1" },
  { value: "MINIO", label: "MinIO", endpointHint: "minio.example.com:9000", regionHint: "us-east-1" },
  { value: "FLYTIGRIS", label: "Tigris (Fly.io)", endpointHint: "fly.storage.tigris.dev", regionHint: "auto" },
  { value: "TEBI", label: "Tebi", endpointHint: "s3.tebi.io", regionHint: "global" },
  { value: "IDRIVE", label: "iDrive e2", endpointHint: "<id>.<region>.idrivee2-<n>.com", regionHint: "us-east-1" },
  { value: "STORJ", label: "Storj", endpointHint: "gateway.storjshare.io", regionHint: "us-1" },
  { value: "HETZNER", label: "Hetzner Object Storage", endpointHint: "fsn1.your-objectstorage.com", regionHint: "fsn1" },
  { value: "VULTR", label: "Vultr Object Storage", endpointHint: "ewr1.vultrobjects.com", regionHint: "ewr1" },
];

export function providerOption(value: S3Provider | "" | undefined): ProviderOption {
  return PROVIDERS.find((p) => p.value === (value ?? "")) ?? PROVIDERS[0];
}
