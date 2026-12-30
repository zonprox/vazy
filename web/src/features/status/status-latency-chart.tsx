import * as React from "react";
import { cn } from "cn";
import {
  Bar,
  BarChart,
  CartesianGrid,
  Rectangle,
  XAxis,
  YAxis,
  type BarShapeProps,
} from "recharts";

import {
  type ChartColorToken,
  type ChartConfig,
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
  chartTokenColor,
  chartTokenSwatchClass,
} from "@/components/ui/chart";
import { usePrefersReducedMotion } from "@/hooks/use-prefers-reduced-motion";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";

export interface StatusLatencyDatum {
  key: string;
  label: string;
  latencyMs: number;
  token: ChartColorToken;
}

interface StatusLatencyChartProps {
  items: readonly StatusLatencyDatum[];
  ariaLabel: string;
  latencyColumnLabel: string;
  unitTemplate: string;
}

function formatLatencyValue(ms: number, locale: "en" | "vi", unitTemplate: string): string {
  const rounded = ms < 10 ? Math.round(ms * 10) / 10 : Math.round(ms);
  return interpolate(unitTemplate, { ms: formatNumber(rounded, locale) });
}

function LatencyBarShape(props: BarShapeProps) {
  const payload = props.payload as StatusLatencyDatum | undefined;
  const fill = payload ? chartTokenColor(payload.token) : chartTokenColor("chart-1");
  const { x, y, width, height, radius, className } = props;
  return (
    <Rectangle
      {...(x !== undefined ? { x } : {})}
      {...(y !== undefined ? { y } : {})}
      {...(width !== undefined ? { width } : {})}
      {...(height !== undefined ? { height } : {})}
      {...(radius !== undefined ? { radius } : {})}
      {...(className !== undefined ? { className } : {})}
      fill={fill}
    />
  );
}

export default function StatusLatencyChart({
  items,
  ariaLabel,
  latencyColumnLabel,
  unitTemplate,
}: StatusLatencyChartProps) {
  const { locale } = useI18n();
  const prefersReducedMotion = usePrefersReducedMotion();

  const visibleItems = React.useMemo(
    () => items.filter((item) => Number.isFinite(item.latencyMs) && item.latencyMs >= 0),
    [items],
  );

  const chartConfig = React.useMemo<ChartConfig>(() => {
    const cfg: ChartConfig = {
      latencyMs: {
        label: latencyColumnLabel,
        token: "chart-1",
      },
    };
    for (const item of visibleItems) {
      cfg[item.key] = {
        label: item.label,
        token: item.token,
      };
    }
    return cfg;
  }, [latencyColumnLabel, visibleItems]);

  if (visibleItems.length === 0) {
    return null;
  }

  return (
    <ChartContainer
      config={chartConfig}
      role="region"
      aria-label={ariaLabel}
      className="aspect-auto h-40 w-full"
    >
      <BarChart
        accessibilityLayer
        data={visibleItems}
        layout="vertical"
        margin={{ top: 4, right: 16, bottom: 4, left: 4 }}
      >
        <CartesianGrid horizontal={false} />
        <XAxis
          type="number"
          tickLine={false}
          axisLine={false}
          tickFormatter={(val: number) => formatLatencyValue(val, locale, unitTemplate)}
        />
        <YAxis
          type="category"
          dataKey="label"
          tickLine={false}
          axisLine={false}
          width={148}
        />
        <ChartTooltip
          cursor={false}
          content={
            <ChartTooltipContent
              hideLabel
              nameKey="key"
              formatter={(value, _name, item) => {
                const payload = item.payload as StatusLatencyDatum | undefined;
                const msNum = typeof value === "number" ? value : Number(value ?? 0);
                return (
                  <div className="flex flex-1 items-center justify-between gap-4">
                    <span className="flex items-center gap-1.5 font-medium text-foreground">
                      <span
                        aria-hidden="true"
                        className={cn(
                          "size-2.5 shrink-0 rounded-[2px]",
                          chartTokenSwatchClass(payload?.token ?? "chart-1"),
                        )}
                      />
                      <span>{payload?.label ?? ""}</span>
                    </span>
                    <span className="font-mono font-medium text-foreground tabular-nums">
                      {formatLatencyValue(msNum, locale, unitTemplate)}
                    </span>
                  </div>
                );
              }}
            />
          }
        />
        <Bar
          dataKey="latencyMs"
          radius={6}
          barSize={16}
          shape={LatencyBarShape}
          isAnimationActive={!prefersReducedMotion}
        />
      </BarChart>
    </ChartContainer>
  );
}
