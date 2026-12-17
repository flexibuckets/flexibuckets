import logo from "@/assets/logo.png";
import { cn } from "@/lib/utils";

export function Logo({ className }: { className?: string }) {
  return (
    <img
      src={logo}
      alt="FlexiBuckets"
      width={1089}
      height={424}
      className={cn("h-11 w-auto [[data-theme=studio]_&]:brightness-200", className)}
    />
  );
}
