import { useRender } from "@base-ui/react/use-render";
import { cn } from "cn";
import { ArrowLeftIcon, GlobeIcon, MoonIcon, SunIcon } from "lucide-react";
import type { ReactElement, ReactNode } from "react";

import { Button } from "@/components/ui/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";

export interface AuthShellProps {
  brandIcon: ReactNode;
  title: string;
  subtitle?: string;
  skipToContentLabel?: string;
  homeAction?: {
    label: string;
    renderLink: ReactElement;
  };
  brandLink?: ReactElement;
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

function AuthBrandLockup({
  brandIcon,
  title,
  brandLink,
}: {
  brandIcon: ReactNode;
  title: string;
  brandLink?: ReactElement | undefined;
}) {
  const inner = useRender({
    defaultTagName: "span",
    render: brandLink,
    props: {
      className: cn(
        "inline-flex items-center gap-2.5 text-foreground",
        brandLink &&
          "rounded-2xl px-2 py-1 transition-opacity hover:opacity-85 focus-visible:ring-3 focus-visible:ring-ring/30 focus-visible:outline-none motion-reduce:transition-none",
      ),
      children: (
        <>
          <span
            className="inline-flex size-8 items-center justify-center text-foreground [&_svg]:size-7"
            aria-hidden="true"
          >
            {brandIcon}
          </span>
          <span>{title}</span>
        </>
      ),
    },
  });

  return <h1 className="font-heading text-lg font-semibold tracking-tight">{inner}</h1>;
}

export function AuthShell({
  brandIcon,
  title,
  subtitle,
  skipToContentLabel,
  homeAction,
  brandLink,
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
          className="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:start-4 focus:rounded-xl focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-foreground focus:shadow-md focus:ring-2 focus:ring-ring focus:outline-none"
        >
          {trimmedSkipToContentLabel}
        </a>
      ) : null}

      <header className="flex w-full items-center gap-2 px-4 pt-4 sm:px-6">
        {homeAction ? (
          <Button variant="ghost" size="sm" render={homeAction.renderLink} nativeButton={false}>
            <ArrowLeftIcon data-icon="inline-start" aria-hidden="true" />
            <span>{homeAction.label}</span>
          </Button>
        ) : null}
        <div className="ms-auto flex items-center gap-1.5">
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={localeAction.onClick}
                  aria-label={`${localeAction.label} ${localeAction.displayCode}`}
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
          <AuthBrandLockup brandIcon={brandIcon} title={title} brandLink={brandLink} />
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
