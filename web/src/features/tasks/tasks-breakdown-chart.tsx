import * as React from "react";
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
} from "@/components/ui/chart";
import { usePrefersReducedMotion } from "@/hooks/use-prefers-reduced-motion";
import { useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";

export interface TaskBreakdownDatum {
  key: string;
  label: string;
  count: number;
  token: ChartColorToken;
}

interface TasksBreakdownChartProps {
  items: readonly TaskBreakdownDatum[];
  ariaLabel: string;
}

function TaskBarShape(props: BarShapeProps) {
  const payload = props.payload as TaskBreakdownDatum | undefined;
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

export default function TasksBreakdownChart({
  items,
  ariaLabel,
}: TasksBreakdownChartProps) {
  const { locale } = useI18n();
  const prefersReducedMotion = usePrefersReducedMotion();

  const visibleItems = React.useMemo(
    () => items.filter((item) => item.count > 0),
    [items],
  );

  const chartConfig = React.useMemo<ChartConfig>(() => {
    const cfg: ChartConfig = {};
    for (const item of visibleItems) {
      cfg[item.key] = {
        label: item.label,
        token: item.token,
      };
    }
    return cfg;
  }, [visibleItems]);

  if (visibleItems.length === 0) {
    return null;
  }

  return (
    <ChartContainer
      config={chartConfig}
      role="region"
      aria-label={ariaLabel}
      className="aspect-auto h-44 w-full"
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
          allowDecimals={false}
          tickLine={false}
          axisLine={false}
          tickFormatter={(val: number) => formatNumber(val, locale)}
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
          content={<ChartTooltipContent hideLabel nameKey="key" />}
        />
        <Bar
          dataKey="count"
          radius={6}
          barSize={16}
          shape={TaskBarShape}
          isAnimationActive={!prefersReducedMotion}
        />
      </BarChart>
    </ChartContainer>
  );
}
