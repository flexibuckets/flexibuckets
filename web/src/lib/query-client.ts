import { QueryClient } from "@tanstack/react-query";
import { ApiError } from "@/api/client";

/** The app's one QueryClient, shared with non-React code such as the upload store. */
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: { retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2 },
  },
});
