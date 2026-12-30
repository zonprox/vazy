import type * as React from "react";
import { cn } from "cn";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

export interface MetricCardProps {
  label: React.ReactNode;
  value: React.ReactNode;
  meta?: React.ReactNode | undefined;
  icon?: React.ComponentType<React.SVGProps<SVGSVGElement>> | undefined;
  badge?: React.ReactNode | undefined;
  variant?: "default" | "surface" | undefined;
  headingAs?: "h2" | "h3" | "div" | undefined;
  className?: string | undefined;
}

export function MetricCard({
  label,
  value,
  meta,
  icon: Icon,
  badge,
  variant = "default",
  headingAs = "div",
  className,
}: MetricCardProps) {
  const titleRender =
    headingAs === "h2" ? <h2 /> : headingAs === "h3" ? <h3 /> : undefined;

  return (
    <Card variant={variant} size="sm" className={className}>
      <CardHeader>
        <CardTitle
          size={variant === "surface" ? "label" : "default"}
          {...(titleRender ? { render: titleRender } : {})}
          className="flex items-center gap-2"
        >
          {Icon ? <Icon className="text-muted-foreground" aria-hidden="true" /> : null}
          <span className="min-w-0 truncate">{label}</span>
        </CardTitle>
        {badge ? <CardAction>{badge}</CardAction> : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-1.5">
        <div
          className={cn(
            "font-semibold tracking-tight tabular-nums",
            variant === "surface" ? "text-lg" : "text-xl",
          )}
        >
          {value}
        </div>
        {meta ? (
          <CardDescription className="text-xs tabular-nums">{meta}</CardDescription>
        ) : null}
      </CardContent>
    </Card>
  );
}
