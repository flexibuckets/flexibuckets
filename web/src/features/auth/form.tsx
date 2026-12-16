import { Loader2 } from "lucide-react";
import { useRef, useState, type FormEvent, type ReactNode } from "react";

import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";

export const NETWORK_ERROR = "Can't reach the server. Check your connection.";

export function errorMessage(e: unknown): string {
  return e instanceof ApiError ? e.message : NETWORK_ERROR;
}

export type FieldErrors = Record<string, string | undefined>;

/**
 * Shared submit handling: validate, ignore a second submit while one is pending,
 * and turn a thrown error into the form's alert.
 */
export function useAuthForm(
  validate: () => FieldErrors,
  run: () => Promise<void>,
  onError?: (e: unknown) => void,
) {
  const [errors, setErrors] = useState<FieldErrors>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const busy = useRef(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (busy.current) return;
    const found = validate();
    setErrors(found);
    setServerError(null);
    if (Object.values(found).some(Boolean)) return;
    busy.current = true;
    setPending(true);
    try {
      await run();
    } catch (err) {
      setServerError(errorMessage(err));
      onError?.(err);
    } finally {
      busy.current = false;
      setPending(false);
    }
  }

  return { errors, serverError, pending, onSubmit };
}

export function passwordError(password: string): string | undefined {
  if (!password) return "Enter a password";
  if (password.length < 8) return "Use at least 8 characters";
  return undefined;
}

export function SubmitRow({
  label,
  pending,
  error,
  extra,
}: {
  label: string;
  pending: boolean;
  error: string | null;
  extra?: ReactNode;
}) {
  return (
    <>
      {error ? (
        <p role="alert" className="text-[13px] text-danger">
          {error}
        </p>
      ) : null}
      {extra}
      <Button type="submit" aria-busy={pending || undefined} className="w-full">
        {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
        {label}
      </Button>
    </>
  );
}
