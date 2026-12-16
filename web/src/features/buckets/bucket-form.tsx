import { useId } from "react";

import type { S3Provider } from "@/api/buckets";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { PROVIDERS, providerOption } from "./providers";

export type BucketFormValues = {
  provider: S3Provider | "";
  bucket: string;
  endpoint: string;
  region: string;
  accessKey: string;
  secretKey: string;
};

export const emptyBucketForm: BucketFormValues = {
  provider: "",
  bucket: "",
  endpoint: "",
  region: "",
  accessKey: "",
  secretKey: "",
};

// Radix Select cannot hold an empty-string value, so the generic option uses a sentinel.
const GENERIC = "generic";

type Props = {
  mode: "connect" | "edit";
  value: BucketFormValues;
  onChange: (patch: Partial<BucketFormValues>) => void;
  disabled?: boolean;
};

/** The fields shared by connect and edit. Edit has no bucket name, and blank keys mean keep. */
export function BucketForm({ mode, value, onChange, disabled }: Props) {
  const providerId = useId();
  const hint = providerOption(value.provider);
  const keyPlaceholder = mode === "edit" ? "Leave blank to keep the current key" : undefined;
  return (
    <div className="grid gap-3.5">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={providerId}>Provider</Label>
        <Select
          value={value.provider || GENERIC}
          onValueChange={(v) => onChange({ provider: v === GENERIC ? "" : (v as S3Provider) })}
          disabled={disabled}
        >
          <SelectTrigger id={providerId}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {PROVIDERS.map((p) => (
              <SelectItem key={p.value || GENERIC} value={p.value || GENERIC}>
                {p.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      {mode === "connect" ? (
        <Field label="Bucket">
          <Input
            value={value.bucket}
            onChange={(e) => onChange({ bucket: e.target.value })}
            autoComplete="off"
            spellCheck={false}
            disabled={disabled}
          />
        </Field>
      ) : null}
      <Field label="Endpoint">
        <Input
          value={value.endpoint}
          onChange={(e) => onChange({ endpoint: e.target.value })}
          placeholder={hint.endpointHint}
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
        />
      </Field>
      <Field label="Region (optional)">
        <Input
          value={value.region}
          onChange={(e) => onChange({ region: e.target.value })}
          placeholder={hint.regionHint}
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
        />
      </Field>
      <Field label="Access key">
        <Input
          value={value.accessKey}
          onChange={(e) => onChange({ accessKey: e.target.value })}
          placeholder={keyPlaceholder}
          autoComplete="off"
          spellCheck={false}
          disabled={disabled}
        />
      </Field>
      <Field label="Secret key">
        <Input
          type="password"
          value={value.secretKey}
          onChange={(e) => onChange({ secretKey: e.target.value })}
          placeholder={keyPlaceholder}
          autoComplete="new-password"
          disabled={disabled}
        />
      </Field>
    </div>
  );
}
