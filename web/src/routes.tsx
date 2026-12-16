import type { QueryClient } from "@tanstack/react-query";
import {
  Link,
  Outlet,
  createRootRouteWithContext,
  createRoute,
  createRouter,
  redirect,
  type ErrorComponentProps,
  type RouterHistory,
} from "@tanstack/react-router";

import { getSetup, me } from "@/api/auth";
import { ApiError, queryKeys } from "@/api/client";
import { Logo } from "@/components/ui/logo";
import { AppShell } from "@/features/shell/app-shell";
import { Home, NotFound } from "@/features/home/home";

export type RouterContext = { queryClient: QueryClient };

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

async function loadSession(queryClient: QueryClient) {
  const [setup, user] = await Promise.all([
    queryClient.ensureQueryData({ queryKey: queryKeys.setup, queryFn: getSetup }),
    queryClient.ensureQueryData({ queryKey: queryKeys.me, queryFn: me }),
  ]);
  return { setup, user };
}

function RootError({ error }: ErrorComponentProps) {
  // A thrown fetch (TypeError) means the server never answered, which is not the same as signed out.
  const message =
    error instanceof ApiError
      ? error.message
      : "Can't reach the server. Check your connection and reload.";
  return (
    <div className="grid min-h-screen place-items-center bg-bg px-6 text-center text-fg">
      <div className="grid justify-items-center gap-4">
        <Logo />
        <p role="alert" className="text-sm text-fg2">
          {message}
        </p>
      </div>
    </div>
  );
}

// Task 5 replaces these with the real auth screens.
function AuthPlaceholder({ title }: { title: string }) {
  return (
    <div className="grid min-h-screen place-items-center bg-bg text-fg">
      <div className="grid justify-items-center gap-3">
        <Logo />
        <h1 className="font-serif text-2xl">{title}</h1>
        <Link to="/signin" className="text-sm text-accent">
          Sign in
        </Link>
      </div>
    </div>
  );
}

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: Outlet,
  errorComponent: RootError,
});

const publicLayout = createRoute({
  getParentRoute: () => rootRoute,
  id: "public",
  beforeLoad: async ({ context }) => {
    const session = await loadSession(context.queryClient);
    if (session.user) throw redirect({ to: "/" });
    return { session };
  },
  component: Outlet,
});

const appLayout = createRoute({
  getParentRoute: () => rootRoute,
  id: "app",
  beforeLoad: async ({ context, location }) => {
    const session = await loadSession(context.queryClient);
    if (session.setup.needsSetup) throw redirect({ to: "/setup" });
    if (!session.user) {
      throw redirect({ to: "/signin", search: { next: location.pathname + location.searchStr } });
    }
    return { session };
  },
  component: AppShell,
});

const homeRoute = createRoute({ getParentRoute: () => appLayout, path: "/", component: Home });
const notFoundRoute = createRoute({ getParentRoute: () => appLayout, path: "$", component: NotFound });

const setupRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/setup",
  beforeLoad: ({ context }) => {
    if (!context.session.setup.needsSetup) throw redirect({ to: "/signin" });
  },
  component: () => <AuthPlaceholder title="Set up FlexiBuckets" />,
});

/** Every public screen except /setup is unreachable until the first account exists. */
function needsSetupGuard({ context }: { context: { session: Awaited<ReturnType<typeof loadSession>> } }) {
  if (context.session.setup.needsSetup) throw redirect({ to: "/setup" });
}

const signinRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/signin",
  validateSearch: (s: Record<string, unknown>): { next?: string } => ({
    next: typeof s.next === "string" ? s.next : undefined,
  }),
  beforeLoad: needsSetupGuard,
  component: () => <AuthPlaceholder title="Sign in" />,
});

const registerRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/register",
  beforeLoad: needsSetupGuard,
  component: () => <AuthPlaceholder title="Create your account" />,
});

const forgotRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/forgot-password",
  beforeLoad: needsSetupGuard,
  component: () => <AuthPlaceholder title="Forgot password" />,
});

const resetRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/reset-password",
  beforeLoad: needsSetupGuard,
  component: () => <AuthPlaceholder title="Reset password" />,
});

const routeTree = rootRoute.addChildren([
  publicLayout.addChildren([setupRoute, signinRoute, registerRoute, forgotRoute, resetRoute]),
  appLayout.addChildren([homeRoute, notFoundRoute]),
]);

export function createAppRouter(queryClient: QueryClient, history?: RouterHistory) {
  return createRouter({ routeTree, context: { queryClient }, history });
}

export type AppRouter = ReturnType<typeof createAppRouter>;

/** A 401 from any call except sign-in and /auth/me: forget everything and go to sign-in. */
export function handleUnauthorized(queryClient: QueryClient, router: AppRouter): void {
  const loc = router.state.location;
  // On sign-in already, there is nothing to return to (and next would point at /signin).
  if (loc.pathname === "/signin") return;
  queryClient.clear();
  void router.navigate({ to: "/signin", search: { next: loc.pathname + loc.searchStr } });
}
