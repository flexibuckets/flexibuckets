import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { register, type SetupState } from "@/api/auth";
import { queryKeys } from "@/api/client";
import { AuthLayout } from "@/components/auth-layout";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SubmitRow, passwordError, useAuthForm } from "./form";

const footer = (
  <Link to="/signin" className="font-bold text-accent hover:underline">
    Sign in instead
  </Link>
);

export function RegisterScreen({ setup }: { setup: SetupState }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");

  const form = useAuthForm(
    () => ({
      name: name.trim() ? undefined : "Enter your name",
      email: email.trim() ? undefined : "Enter your email",
      password: passwordError(password),
    }),
    async () => {
      const user = await register(email.trim(), password, name.trim());
      queryClient.setQueryData(queryKeys.me, user);
      await navigate({ to: "/" });
    },
  );

  if (!setup.signupsAllowed) {
    return (
      <AuthLayout title="Create your account" footer={footer}>
        <p className="text-sm text-fg2">Sign-ups are turned off on this server. Ask the admin for an account.</p>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title="Create your account" footer={footer}>
      <form onSubmit={form.onSubmit} noValidate className="grid gap-4">
        <Field label="Name" error={form.errors.name}>
          <Input autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Email" error={form.errors.email}>
          <Input type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <Field label="Password" error={form.errors.password}>
          <Input type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <SubmitRow label="Create account" pending={form.pending} error={form.serverError} />
      </form>
    </AuthLayout>
  );
}
