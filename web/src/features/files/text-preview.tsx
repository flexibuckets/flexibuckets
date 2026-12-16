import { useQuery } from "@tanstack/react-query";

import { api } from "@/api/client";

/** The API signs the URL. The browser reads the bytes directly from storage. */
export function TextPreview({ fileId }: { fileId: string }) {
  const text = useQuery({
    queryKey: ["text-preview", fileId],
    queryFn: async ({ signal }) => {
      const signed = await api<{ url: string }>(`/files/${fileId}/download?inline=1`, { signal });
      const response = await fetch(signed.url, { signal, credentials: "omit" });
      if (!response.ok) throw new Error("Preview unavailable");
      return response.text();
    },
    retry: false,
    staleTime: 60_000,
  });
  if (text.isPending) return <p className="text-sm text-muted" aria-busy="true">Loading preview…</p>;
  if (text.isError) return <p role="alert" className="text-sm text-muted">Can't show a preview of this file.</p>;
  return <pre className="whitespace-pre-wrap break-words font-mono text-[13px] text-fg">{text.data}</pre>;
}
