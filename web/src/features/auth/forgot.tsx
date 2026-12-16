import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { forgotPassword } from "@/api/auth";
import { AuthLayout } from "@/components/auth-layout";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { ApiError } from "@/api/client";
import { SubmitRow, useAuthForm } from "./form";

export function ForgotScreen() {
  const [email, setEmail] = useState("");
  const [sent, setSent] = useState(false);

  const form = useAuthForm(
    () => ({ email: email.trim() ? undefined : "Enter your email" }),
    async () => {
      try {
        await forgotPassword(email.trim());
      } catch (e) {
        // Same answer for every email, so a 4xx must not reveal whether the account exists.
        if (!(e instanceof ApiError) || e.status === 429 || e.status >= 500) throw e;
      }
      setSent(true);
    },
  );

  return (
    <AuthLayout
      title="Reset your password"
      subtitle="Enter your email and we'll send a reset link."
      footer={
        <Link to="/signin" className="font-bold text-accent hover:underline">
          Back to sign in
        </Link>
      }
    >
      {sent ? (
        <p role="status" className="text-sm text-fg2">
          If an account exists for that email, a reset link is on its way.
        </p>
      ) : (
        <form onSubmit={form.onSubmit} noValidate className="grid gap-4">
          <Field label="Email" error={form.errors.email}>
            <Input type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
          </Field>
          <SubmitRow label="Send reset link" pending={form.pending} error={form.serverError} />
        </form>
      )}
    </AuthLayout>
  );
}
