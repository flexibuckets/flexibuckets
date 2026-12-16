export type UploadHttpCode = "cors" | "expired" | "http";

/** A presigned PUT failed. status 0 means the browser blocked or lost the request (usually bucket CORS). */
export class UploadHttpError extends Error {
  status: number;
  code: UploadHttpCode;
  constructor(status: number, code: UploadHttpCode) {
    super(code === "cors" ? "The upload was blocked" : `Upload failed (${status})`);
    this.name = "UploadHttpError";
    this.status = status;
    this.code = code;
  }
}

function classify(status: number, body: string): UploadHttpError {
  if (status === 0) return new UploadHttpError(0, "cors");
  if (status === 403 && /AccessDenied|Request has expired/.test(body)) return new UploadHttpError(403, "expired");
  return new UploadHttpError(status, "http");
}

/** PUT a body to a presigned S3 URL with upload progress. Never sends cookies. */
export function putWithProgress(
  url: string,
  body: Blob,
  opts: { contentType?: string; signal?: AbortSignal; onProgress?: (loaded: number) => void },
): Promise<void> {
  return new Promise((resolve, reject) => {
    if (opts.signal?.aborted) {
      reject(new DOMException("Aborted", "AbortError"));
      return;
    }
    const xhr = new XMLHttpRequest();
    xhr.open("PUT", url);
    xhr.withCredentials = false;
    if (opts.contentType) xhr.setRequestHeader("Content-Type", opts.contentType);
    xhr.upload.onprogress = (e) => opts.onProgress?.(e.loaded);
    const onAbort = () => xhr.abort();
    const done = () => opts.signal?.removeEventListener("abort", onAbort);
    xhr.onload = () => {
      done();
      if (xhr.status >= 200 && xhr.status < 300) resolve();
      else reject(classify(xhr.status, xhr.responseText ?? ""));
    };
    xhr.onerror = () => {
      done();
      reject(classify(0, ""));
    };
    xhr.onabort = () => {
      done();
      reject(new DOMException("Aborted", "AbortError"));
    };
    opts.signal?.addEventListener("abort", onAbort);
    xhr.send(body);
  });
}
