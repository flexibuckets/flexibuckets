import * as React from "react";

import { cn } from "@/lib/utils";
import { Label } from "./label";

interface FieldProps {
  label: string;
  error?: string | null;
  children: React.ReactElement<{ id?: string; "aria-invalid"?: boolean; "aria-describedby"?: string }>;
  className?: string;
}

/** A labelled control with an optional error. The child receives the id that links the label. */
export function Field({ label, error, children, className }: FieldProps) {
  const generated = React.useId();
  const id = children.props.id ?? generated;
  const errorId = `${id}-error`;
  return (
    <div className={cn("flex flex-col gap-1.5", className)}>
      <Label htmlFor={id}>{label}</Label>
      {React.cloneElement(children, {
        id,
        "aria-invalid": error ? true : undefined,
        "aria-describedby": [children.props["aria-describedby"], error ? errorId : undefined].filter(Boolean).join(" ") || undefined,
      })}
      {error ? (
        <p id={errorId} role="alert" className="text-[13px] text-danger">
          {error}
        </p>
      ) : null}
    </div>
  );
}
