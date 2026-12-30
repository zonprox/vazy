import { ArrowUpRightIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { interpolate, useI18n } from "@/i18n/context";

export const BRAND_CREDIT_URL = "https://muoi.net";

export interface BrandCreditProps {
  copyright?: string | undefined;
  prefix: string;
  brand: string;
  href?: string | undefined;
  opensInNewTabLabel?: string | undefined;
  layout?: "inline" | "stacked" | undefined;
}

export function BrandCredit({
  copyright,
  prefix,
  brand,
  href = BRAND_CREDIT_URL,
  opensInNewTabLabel,
  layout = "inline",
}: BrandCreditProps) {
  const attribution = (
    <>
      <span>{prefix}</span>
      <Button
        variant="link"
        size="xs"
        render={<a href={href} target="_blank" rel="noopener noreferrer" />}
        nativeButton={false}
      >
        <span>{brand}</span>
        {opensInNewTabLabel ? <span className="sr-only"> ({opensInNewTabLabel})</span> : null}
        <ArrowUpRightIcon data-icon="inline-end" aria-hidden="true" />
      </Button>
    </>
  );

  if (!copyright) {
    return (
      <p
        data-slot="brand-credit"
        className="inline-flex flex-wrap items-center justify-center gap-1 text-xs text-muted-foreground"
      >
        {attribution}
      </p>
    );
  }

  if (layout === "stacked") {
    return (
      <div
        data-slot="brand-credit"
        data-layout="stacked"
        className="flex flex-col items-start gap-0.5 text-xs text-muted-foreground"
      >
        <p>{copyright}</p>
        <p className="inline-flex flex-wrap items-center gap-1">{attribution}</p>
      </div>
    );
  }

  return (
    <div
      data-slot="brand-credit"
      data-layout="inline"
      className="inline-flex flex-wrap items-center justify-center gap-x-2 gap-y-1 text-xs text-muted-foreground"
    >
      <span>{copyright}</span>
      <span aria-hidden="true">·</span>
      <span className="inline-flex flex-wrap items-center justify-center gap-1">{attribution}</span>
    </div>
  );
}

export function VazyBrandCredit({
  layout = "inline",
}: {
  layout?: "inline" | "stacked" | undefined;
}) {
  const { t } = useI18n();
  return (
    <BrandCredit
      layout={layout}
      copyright={interpolate(t.common.brandCopyright, {
        year: String(new Date().getFullYear()),
      })}
      prefix={t.common.brandCreditPrefix}
      brand={t.common.brandCreditName}
      href={BRAND_CREDIT_URL}
      opensInNewTabLabel={t.common.opensInNewTab}
    />
  );
}
