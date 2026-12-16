import type { QueryClient } from "@tanstack/react-query";
import {
  Outlet,
  createRootRouteWithContext,
  createRoute,
  createRouter,
  redirect,
  useRouter,
  type ErrorComponentProps,
  type RouterHistory,
} from "@tanstack/react-router";

import { getSetup, me } from "@/api/auth";
import { listBuckets } from "@/api/buckets";
import { ApiError, queryKeys } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Logo } from "@/components/ui/logo";
import { AppShell } from "@/features/shell/app-shell";
import { ForgotScreen } from "@/features/auth/forgot";
import { RegisterScreen } from "@/features/auth/register";
import { ResetScreen } from "@/features/auth/reset";
import { SetupScreen } from "@/features/auth/setup";
import { SigninScreen } from "@/features/auth/signin";
import { FileBrowser, validateBrowserSearch } from "@/features/files/browser";
import { SearchPage, validateSearch } from "@/features/files/search-page";
import { Home, NotFound } from "@/features/home/home";
import { TrashPage } from "@/features/trash/trash-page";
import { PublicSharePage, PublicUploadPage } from "@/features/public/pages";
import { SharedPage } from "@/features/shares/share";
import { UploadLinksPage } from "@/features/manage/links";
import { JoinTeamPage, TeamPage, TeamsPage } from "@/features/manage/teams";
import { SettingsPage } from "@/features/manage/settings";
import { ActivityPage, StatsPage } from "@/features/manage/activity";

export type RouterContext = { queryClient: QueryClient };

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
      : error instanceof TypeError
        ? "Can't reach the server. Check your connection and reload."
        : "Something went wrong. Reload the page to try again.";
  return (
    <div className="grid min-h-screen place-items-center bg-bg px-6 text-center text-fg">
      <div className="grid justify-items-center gap-4">
        <Logo />
        <p role="alert" className="text-sm text-fg2">
          {message}
        </p>
        {error instanceof ApiError ? null : (
          <Button variant="secondary" onClick={() => window.location.reload()}>
            Reload
          </Button>
        )}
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

const homeRoute = createRoute({
  getParentRoute: () => appLayout,
  path: "/",
  beforeLoad: async ({ context }) => {
    const buckets = await context.queryClient.ensureQueryData({ queryKey: queryKeys.buckets, queryFn: listBuckets });
    if (buckets.length > 0) throw redirect({ to: "/b/$bucketId", params: { bucketId: buckets[0].id } });
  },
  component: Home,
  errorComponent: function HomeLoadError({ error, reset }) {
    const router = useRouter();
    return <div role="alert" className="space-y-3 py-6">
      <p>{error instanceof ApiError ? error.message : "Couldn't load your buckets. Check your connection."}</p>
      <Button variant="secondary" onClick={() => { reset(); void router.invalidate(); }}>Try again</Button>
    </div>;
  },
});
const bucketRoute = createRoute({
  getParentRoute: () => appLayout,
  path: "/b/$bucketId",
  validateSearch: validateBrowserSearch,
  component: FileBrowser,
});
const bucketTrashRoute = createRoute({
  getParentRoute: () => appLayout,
  path: "/b/$bucketId/trash",
  component: function BucketTrash() {
    const { bucketId } = bucketTrashRoute.useParams();
    return <TrashPage bucketId={bucketId} />;
  },
});
const bucketSearchRoute = createRoute({
  getParentRoute: () => appLayout,
  path: "/b/$bucketId/search",
  validateSearch,
  component: function BucketSearch() {
    const { bucketId } = bucketSearchRoute.useParams();
    const { q } = bucketSearchRoute.useSearch();
    return <SearchPage key={`${bucketId}/${q}`} bucketId={bucketId} q={q} />;
  },
});
const trashRoute = createRoute({
  getParentRoute: () => appLayout,
  path: "/trash",
  beforeLoad: async ({ context }) => {
    const buckets = await context.queryClient.ensureQueryData({ queryKey: queryKeys.buckets, queryFn: listBuckets });
    if (buckets.length === 0) throw redirect({ to: "/" });
    throw redirect({ to: "/b/$bucketId/trash", params: { bucketId: buckets[0].id } });
  },
});
const notFoundRoute = createRoute({ getParentRoute: () => appLayout, path: "$", component: NotFound });
const sharedRoute = createRoute({ getParentRoute: () => appLayout, path: "/shared", component: SharedPage });
const linksRoute = createRoute({ getParentRoute: () => appLayout, path: "/upload-links", component: UploadLinksPage });
const teamsRoute = createRoute({ getParentRoute: () => appLayout, path: "/teams", component: TeamsPage });
const teamRoute = createRoute({ getParentRoute: () => appLayout, path: "/teams/$teamId", component: function Team() {
  return <TeamPage id={teamRoute.useParams().teamId} />;
} });
const joinRoute = createRoute({ getParentRoute: () => appLayout, path: "/join/$code", component: function Join() {
  return <JoinTeamPage code={joinRoute.useParams().code} />;
} });
const settingsRoute = createRoute({ getParentRoute: () => appLayout, path: "/settings", component: SettingsPage });
const settingsSectionRoute = createRoute({ getParentRoute: () => appLayout, path: "/settings/$section", component: function SettingsSection() {
  return <SettingsPage key={settingsSectionRoute.useParams().section} section={settingsSectionRoute.useParams().section} />;
} });
const activityRoute = createRoute({ getParentRoute: () => appLayout, path: "/activity", component: ActivityPage });
const statsRoute = createRoute({ getParentRoute: () => appLayout, path: "/stats", component: StatsPage });

const setupRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/setup",
  beforeLoad: ({ context }) => {
    if (!context.session.setup.needsSetup) throw redirect({ to: "/signin" });
  },
  component: SetupScreen,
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
  component: function Signin() {
    const { session } = signinRoute.useRouteContext();
    return <SigninScreen setup={session.setup} next={signinRoute.useSearch().next} />;
  },
});

const registerRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/register",
  beforeLoad: needsSetupGuard,
  component: function Register() {
    return <RegisterScreen setup={registerRoute.useRouteContext().session.setup} />;
  },
});

const forgotRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/forgot-password",
  beforeLoad: needsSetupGuard,
  component: function Forgot() {
    return <ForgotScreen setup={forgotRoute.useRouteContext().session.setup} />;
  },
});

const resetRoute = createRoute({
  getParentRoute: () => publicLayout,
  path: "/reset-password",
  beforeLoad: needsSetupGuard,
  component: ResetScreen,
});

const publicShareRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/s/$token",
  component: function PublicShare() {
    return <PublicSharePage token={publicShareRoute.useParams().token} />;
  },
});
const publicUploadRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/u/$token",
  component: function PublicUpload() {
    return <PublicUploadPage token={publicUploadRoute.useParams().token} />;
  },
});

const routeTree = rootRoute.addChildren([
  publicShareRoute,
  publicUploadRoute,
  publicLayout.addChildren([setupRoute, signinRoute, registerRoute, forgotRoute, resetRoute]),
  appLayout.addChildren([homeRoute, bucketRoute, bucketSearchRoute, bucketTrashRoute, trashRoute, sharedRoute, linksRoute,
    teamsRoute, teamRoute, joinRoute, settingsRoute, settingsSectionRoute, activityRoute, statsRoute, notFoundRoute]),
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

declare module "@tanstack/react-router" {
  interface Register {
    router: AppRouter;
  }
}
