import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { forgotPassword, type SetupState } from "@/api/auth";
import { AuthLayout } from "@/components/auth-layout";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SubmitRow, useAuthForm } from "./form";

export function ForgotScreen({ setup }: { setup: SetupState }) {
  const [email, setEmail] = useState("");
  const [sent, setSent] = useState(false);

  const form = useAuthForm(
    () => ({ email: email.trim() ? undefined : "Enter your email" }),
    async () => {
      // A 400 is an input error (for example a malformed email) and says nothing about accounts.
      await forgotPassword(email.trim());
      setSent(true);
    },
  );

  return (
    <AuthLayout
      title="Reset your password"
      subtitle={setup.passwordReset ? "Enter your email and we'll send a reset link." : undefined}
      footer={
        <Link to="/signin" className="font-bold text-accent hover:underline">
          Back to sign in
        </Link>
      }
    >
      {!setup.passwordReset ? (
        <p role="status" className="text-sm text-fg2">
          Password reset by email isn't set up on this server. Ask your admin.
        </p>
      ) : sent ? (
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
