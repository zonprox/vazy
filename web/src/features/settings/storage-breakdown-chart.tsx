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
import { useI18n } from "@/i18n/context";
import { formatFileSize, formatNumber } from "@/i18n/formatters";

export interface StorageBreakdownDatum {
  key: string;
  label: string;
  bytes: number;
  count: number;
  token: ChartColorToken;
}

export interface StorageBreakdownChartProps {
  items: readonly StorageBreakdownDatum[];
  ariaLabel: string;
  sizeColumnLabel: string;
  countColumnLabel: string;
}

function StorageBarShape(props: BarShapeProps) {
  const payload = props.payload as StorageBreakdownDatum | undefined;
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

export default function StorageBreakdownChart({
  items,
  ariaLabel,
  sizeColumnLabel,
  countColumnLabel,
}: StorageBreakdownChartProps) {
  const { locale } = useI18n();
  const prefersReducedMotion = usePrefersReducedMotion();

  const visibleItems = React.useMemo(
    () => items.filter((item) => item.bytes > 0).toSorted((a, b) => b.bytes - a.bytes),
    [items],
  );

  const chartConfig = React.useMemo<ChartConfig>(() => {
    const cfg: ChartConfig = {
      bytes: {
        label: sizeColumnLabel,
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
  }, [sizeColumnLabel, visibleItems]);

  if (visibleItems.length === 0) {
    return null;
  }

  return (
    <ChartContainer
      config={chartConfig}
      role="region"
      aria-label={ariaLabel}
      className="aspect-auto h-52 w-full"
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
          tickFormatter={(val: number) => formatFileSize(val, locale)}
        />
        <YAxis
          type="category"
          dataKey="label"
          tickLine={false}
          axisLine={false}
          width={112}
        />
        <ChartTooltip
          cursor={false}
          content={
            <ChartTooltipContent
              hideLabel
              nameKey="key"
              formatter={(value, _name, item) => {
                const payload = item.payload as StorageBreakdownDatum | undefined;
                const bytesNum = typeof value === "number" ? value : Number(value ?? 0);
                return (
                  <div className="flex flex-1 flex-col gap-1">
                    <div className="flex items-center justify-between gap-4">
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
                        {formatFileSize(bytesNum, locale)}
                      </span>
                    </div>
                    {payload ? (
                      <div className="flex items-center justify-between gap-4 text-muted-foreground">
                        <span>{countColumnLabel}</span>
                        <span className="font-mono tabular-nums">
                          {formatNumber(payload.count, locale)}
                        </span>
                      </div>
                    ) : null}
                  </div>
                );
              }}
            />
          }
        />
        <Bar
          dataKey="bytes"
          radius={6}
          barSize={18}
          shape={StorageBarShape}
          isAnimationActive={!prefersReducedMotion}
        />
      </BarChart>
    </ChartContainer>
  );
}
