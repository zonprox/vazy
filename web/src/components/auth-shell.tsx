import { GlobeIcon, MoonIcon, SunIcon } from "lucide-react";
import type { ReactNode } from "react";

import { Button } from "@/components/ui/button";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";

export interface AuthShellProps {
  brandIcon: ReactNode;
  title: string;
  subtitle?: string;
  skipToContentLabel?: string;
  footer?: ReactNode;
  localeAction: {
    label: string;
    displayCode: string;
    onClick: () => void;
  };
  themeAction: {
    isDark: boolean;
    label: string;
    onClick: () => void;
  };
  children: ReactNode;
}

export function AuthShell({
  brandIcon,
  title,
  subtitle,
  skipToContentLabel,
  footer,
  localeAction,
  themeAction,
  children,
}: AuthShellProps) {
  const trimmedSkipToContentLabel = skipToContentLabel?.trim();

  return (
    <div className="relative flex min-h-dvh flex-col bg-background text-foreground">
      {trimmedSkipToContentLabel ? (
        <a
          href="#main-content"
          data-slot="skip-link"
          className="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:start-4 focus:z-50 focus:rounded-xl focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-foreground focus:shadow-md focus:ring-3 focus:ring-ring/30 focus:outline-none"
        >
          {trimmedSkipToContentLabel}
        </a>
      ) : null}

      <header className="flex w-full items-center gap-2 px-4 pt-4 sm:px-6">
        <div className="ms-auto flex items-center gap-1.5">
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={localeAction.onClick}
                  aria-label={localeAction.label}
                />
              }
            >
              <GlobeIcon data-icon="inline-start" aria-hidden="true" />
              <span>{localeAction.displayCode}</span>
            </TooltipTrigger>
            <TooltipContent side="bottom">{localeAction.label}</TooltipContent>
          </Tooltip>
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  onClick={themeAction.onClick}
                  aria-label={themeAction.label}
                />
              }
            >
              {themeAction.isDark ? <SunIcon aria-hidden="true" /> : <MoonIcon aria-hidden="true" />}
            </TooltipTrigger>
            <TooltipContent side="bottom">{themeAction.label}</TooltipContent>
          </Tooltip>
        </div>
      </header>

      <main
        id="main-content"
        tabIndex={-1}
        className="mx-auto flex w-full max-w-[420px] flex-1 flex-col justify-center gap-6 px-4 py-8 outline-none"
      >
        <div className="flex flex-col items-center gap-1.5 text-center">
          <h1 className="font-heading text-lg font-semibold tracking-tight">
            <span className="inline-flex items-center gap-2.5 text-foreground">
              <span
                className="inline-flex size-8 items-center justify-center text-foreground [&_svg]:size-7"
                aria-hidden="true"
              >
                {brandIcon}
              </span>
              <span>{title}</span>
            </span>
          </h1>
          {subtitle ? <p className="text-sm text-muted-foreground">{subtitle}</p> : null}
        </div>
        {children}
      </main>
      {footer ? (
        <footer className="mx-auto w-full max-w-[420px] px-4 pb-6 text-center text-xs text-muted-foreground">
          {footer}
        </footer>
      ) : null}
    </div>
  );
}
