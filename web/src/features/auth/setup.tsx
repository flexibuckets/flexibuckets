import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";

import { getSetup, register, type SetupState } from "@/api/auth";
import { queryKeys } from "@/api/client";
import { AuthLayout } from "@/components/auth-layout";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SubmitRow, passwordError, useAuthForm } from "./form";

export function SetupScreen() {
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
      // Guards read the cache without revalidating, so refresh both before leaving.
      queryClient.setQueryData(queryKeys.me, user);
      try {
        await queryClient.fetchQuery({ queryKey: queryKeys.setup, queryFn: getSetup, staleTime: 0 });
      } catch {
        // The admin exists now whatever the refetch said, so don't strand them on /setup.
        queryClient.setQueryData<SetupState>(queryKeys.setup, (old) => ({
          signupsAllowed: true,
          passwordReset: false,
          ...old,
          needsSetup: false,
        }));
      }
      await navigate({ to: "/" });
    },
  );

  return (
    <AuthLayout title="Set up FlexiBuckets" subtitle="Create the admin account for this server.">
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
        <SubmitRow label="Create admin account" pending={form.pending} error={form.serverError} />
      </form>
    </AuthLayout>
  );
}
