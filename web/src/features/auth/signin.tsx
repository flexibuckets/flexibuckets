import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { login, type SetupState } from "@/api/auth";
import { queryKeys } from "@/api/client";
import { AuthLayout } from "@/components/auth-layout";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { safeNext } from "@/lib/safe-next";
import { SubmitRow, useAuthForm } from "./form";

export function SigninScreen({ setup, next }: { setup: SetupState; next?: string }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");

  const form = useAuthForm(
    () => ({
      email: email.trim() ? undefined : "Enter your email",
      password: password ? undefined : "Enter your password",
    }),
    async () => {
      const user = await login(email.trim(), password);
      queryClient.setQueryData(queryKeys.me, user);
      // safeNext guarantees a same-site path; navigate by href keeps its query string.
      const destination = safeNext(next);
      if (destination === "/") await navigate({ to: "/" });
      else await navigate({ href: destination });
    },
  );

  const link = "font-bold text-accent hover:underline";
  return (
    <AuthLayout
      title="Welcome back"
      subtitle="Sign in to your files."
      footer={
        setup.signupsAllowed ? (
          <Link to="/register" className={link}>
            Create an account
          </Link>
        ) : null
      }
    >
      <form onSubmit={form.onSubmit} noValidate className="grid gap-4">
        <Field label="Email" error={form.errors.email}>
          <Input type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <Field label="Password" error={form.errors.password}>
          <Input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <SubmitRow
          label="Sign in"
          pending={form.pending}
          error={form.serverError}
          extra={
            setup.passwordReset ? (
              <Link to="/forgot-password" className={`text-sm ${link}`}>
                Forgot password?
              </Link>
            ) : (
              <span className="text-sm text-fg3">Forgot your password? Ask your admin.</span>
            )
          }
        />
      </form>
    </AuthLayout>
  );
}
