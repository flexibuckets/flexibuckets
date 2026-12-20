import { Link } from "@tanstack/react-router";
import { Box } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useBucketDialogs } from "@/features/buckets/bucket-dialogs";

/** Only reached with no buckets: the route sends everyone else to their first bucket. */
export function Home() {
  const { openConnect } = useBucketDialogs();
  return (
    <>
      <h1 className="my-2.5 font-serif text-[30px] font-medium">Your files</h1>
      <Card className="mt-4 grid place-items-center gap-2 px-6 py-14 text-center">
        <span aria-hidden="true" className="mb-1 grid h-12 w-12 place-items-center rounded-card bg-t1b text-t1">
          <Box className="h-6 w-6" />
        </span>
        <h2 className="font-serif text-[19px] font-medium">Connect your first bucket</h2>
        <p className="max-w-md text-sm text-muted">
          Connect an S3-compatible bucket, then choose whether to sync its existing files and folders.
        </p>
        <Button className="mt-3" onClick={openConnect}>
          Connect a bucket
        </Button>
      </Card>
    </>
  );
}

export function NotFound() {
  return (
    <>
      <h1 className="my-2.5 font-serif text-[30px] font-medium">Page not found</h1>
      <p className="text-sm text-muted">That page doesn't exist, or it moved.</p>
      <Link to="/" className="mt-4 inline-block text-sm font-bold text-accent hover:underline">
        Back to Files
      </Link>
    </>
  );
}
