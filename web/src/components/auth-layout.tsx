import type { ReactNode } from "react";

import { Card } from "@/components/ui/card";
import { Logo } from "@/components/ui/logo";
import { ThemeToggle } from "@/features/shell/theme-toggle";

interface AuthLayoutProps {
  title: string;
  subtitle?: string;
  children: ReactNode;
  footer?: ReactNode;
}

export function AuthLayout({ title, subtitle, children, footer }: AuthLayoutProps) {
  return (
    <div className="relative grid min-h-screen place-items-center bg-bg px-4 py-10 text-fg">
      <div className="absolute right-4 top-4">
        <ThemeToggle />
      </div>
      <div className="grid w-full justify-items-center gap-6">
        <Logo />
        <Card className="w-full max-w-[400px] p-8">
          <h1 className="font-serif text-[28px] font-medium leading-tight">{title}</h1>
          {subtitle ? <p className="mt-1.5 text-sm text-fg2">{subtitle}</p> : null}
          <div className="mt-6">{children}</div>
        </Card>
        {footer ? <div className="flex gap-4 text-sm">{footer}</div> : null}
      </div>
    </div>
  );
}
