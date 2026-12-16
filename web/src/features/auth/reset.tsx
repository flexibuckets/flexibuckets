import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { resetPassword } from "@/api/auth";
import { ApiError } from "@/api/client";
import { AuthLayout } from "@/components/auth-layout";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SubmitRow, passwordError, useAuthForm } from "./form";

const newLink = (
  <Link to="/forgot-password" className="font-bold text-accent hover:underline">
    Request a new link
  </Link>
);

function tokenFromHash(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";
}

export function ResetScreen() {
  const navigate = useNavigate();
  const hash = useRouterState({ select: (s) => s.location.hash });
  // Keep the token after the hash is stripped from the URL.
  const token = useRef(tokenFromHash(hash));
  if (!token.current) token.current = tokenFromHash(hash);

  useEffect(() => {
    if (!token.current) return;
    const { pathname, search } = window.location;
    window.history.replaceState(window.history.state, "", pathname + search);
  }, []);

  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [expired, setExpired] = useState(false);

  const form = useAuthForm(
    () => ({
      password: passwordError(password),
      confirm: password && confirm !== password ? "Passwords don't match" : confirm ? undefined : "Confirm your password",
    }),
    async () => {
      await resetPassword(token.current, password);
      toast.success("Password changed. Sign in with your new password.");
      await navigate({ to: "/signin", search: {} });
    },
    (e) => setExpired(e instanceof ApiError && e.code === "invalid_token"),
  );

  if (!token.current) {
    return (
      <AuthLayout title="Choose a new password" footer={newLink}>
        <p className="text-sm text-fg2">This reset link is incomplete</p>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title="Choose a new password" footer={expired ? newLink : null}>
      <form onSubmit={form.onSubmit} noValidate className="grid gap-4">
        <Field label="New password" error={form.errors.password}>
          <Input type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <Field label="Confirm password" error={form.errors.confirm}>
          <Input type="password" autoComplete="new-password" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
        </Field>
        <SubmitRow label="Change password" pending={form.pending} error={form.serverError} />
      </form>
    </AuthLayout>
  );
}
