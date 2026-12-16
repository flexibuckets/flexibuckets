import { NO_CORS_PROVIDERS, type S3Provider } from "@/api/buckets";

const WHERE: Partial<Record<S3Provider, string>> = {
  BACKBLAZE: "In the B2 console, open the bucket's CORS Rules and add a custom rule.",
  IDRIVE: "In the e2 console, open the bucket's CORS settings.",
  STORJ:
    "Storj buckets allow all origins by default, so uploads should work; if they don't, check the access grant's permissions.",
};

/** Manual steps for providers whose S3 API cannot set CORS. Renders nothing for the others. */
export function CorsHelp({ provider }: { provider?: S3Provider | "" }) {
  if (!provider || !NO_CORS_PROVIDERS.includes(provider)) return null;
  return (
    <div className="grid gap-3 text-sm text-fg2">
      <p>{WHERE[provider]}</p>
      <dl className="grid gap-2.5 rounded-field border border-line bg-bg p-3.5">
        <div>
          <dt className="text-[13px] font-bold text-muted">Allowed origin</dt>
          <dd className="break-all font-mono text-[13px] text-fg">{window.location.origin}</dd>
        </div>
        <div>
          <dt className="text-[13px] font-bold text-muted">Allowed methods</dt>
          <dd className="font-mono text-[13px] text-fg">GET, PUT, HEAD</dd>
        </div>
        <div>
          <dt className="text-[13px] font-bold text-muted">Allowed headers</dt>
          <dd className="font-mono text-[13px] text-fg">*</dd>
        </div>
        <div>
          <dt className="text-[13px] font-bold text-muted">Exposed header</dt>
          <dd className="font-mono text-[13px] text-fg">ETag</dd>
        </div>
      </dl>
    </div>
  );
}
