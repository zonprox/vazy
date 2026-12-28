import * as React from "react";
import { BriefcaseBusinessIcon, TriangleAlertIcon } from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Separator } from "@/components/ui/separator";
import { ZaloAutoRepliesSection } from "@/features/connections/zalo-auto-replies-section";
import { ZaloBanksSection } from "@/features/connections/zalo-banks-section";
import { ZaloCatalogsSection } from "@/features/connections/zalo-catalogs-section";
import { ZaloProductsSection } from "@/features/connections/zalo-products-section";
import { useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { api } from "@/lib/api";
import {
  zaloApi,
  type ZaloAutoReplyDTO,
  type ZaloBankAccountDTO,
  type ZaloBankInfoDTO,
  type ZaloBusinessStateDTO,
  type ZaloCatalogDTO,
  type ZaloProductDTO,
} from "@/lib/api-zalo";

export function ZaloBusinessTab({
  accountId,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { locale, t } = useI18n();

  const [loading, setLoading] = React.useState(true);
  const [banksError, setBanksError] = React.useState<string | null>(null);
  const [businessError, setBusinessError] = React.useState<string | null>(null);

  const [banks, setBanks] = React.useState<ZaloBankInfoDTO[]>([]);
  const [bankAccounts, setBankAccounts] = React.useState<ZaloBankAccountDTO[]>([]);
  const [business, setBusiness] = React.useState<ZaloBusinessStateDTO | null>(null);
  const [hasAutonomousScope, setHasAutonomousScope] = React.useState(false);

  const reqIdRef = React.useRef(0);

  const load = React.useCallback(async () => {
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setBanksError(null);
    setBusinessError(null);
    try {
      const [banksRes, bizRes, scopesRes] = await Promise.allSettled([
        zaloApi.account.listBanks(accountId),
        zaloApi.account.getBusiness(accountId),
        api.scopes.list(accountId),
      ]);
      if (reqIdRef.current !== reqId) return;

      if (banksRes.status === "fulfilled") {
        setBanks(banksRes.value.banks);
        setBankAccounts(banksRes.value.accounts);
      } else {
        setBanks([]);
        setBankAccounts([]);
        setBanksError(
          banksRes.reason instanceof Error ? banksRes.reason.message : t.common.errorGeneric,
        );
      }

      if (bizRes.status === "fulfilled") {
        setBusiness(bizRes.value);
      } else {
        setBusiness(null);
        setBusinessError(
          bizRes.reason instanceof Error ? bizRes.reason.message : t.common.errorGeneric,
        );
      }

      if (scopesRes.status === "fulfilled") {
        setHasAutonomousScope(
          scopesRes.value.some((s) => s.account_id === accountId && s.mode === "autonomous"),
        );
      } else {
        setHasAutonomousScope(false);
      }
    } finally {
      if (reqIdRef.current === reqId) {
        setLoading(false);
      }
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void load();
    return () => {
      reqIdRef.current += 1;
    };
  }, [load]);

  const handleAutoRepliesChange = React.useCallback(
    (updater: (prev: ZaloAutoReplyDTO[]) => ZaloAutoReplyDTO[]) => {
      setBusiness((prev) => (prev ? { ...prev, auto_replies: updater(prev.auto_replies) } : prev));
    },
    [],
  );

  const handleCatalogsChange = React.useCallback(
    (updater: (prev: ZaloCatalogDTO[]) => ZaloCatalogDTO[]) => {
      setBusiness((prev) => (prev ? { ...prev, catalogs: updater(prev.catalogs) } : prev));
    },
    [],
  );

  const handleCatalogDeleted = React.useCallback((catalogId: string) => {
    setBusiness((prev) =>
      prev
        ? {
            ...prev,
            catalogs: prev.catalogs.filter((c) => c.id !== catalogId),
            products: prev.products.filter((p) => p.catalog_id !== catalogId),
          }
        : prev,
    );
  }, []);

  const handleProductCreated = React.useCallback((product: ZaloProductDTO) => {
    setBusiness((prev) => {
      if (!prev) return prev;
      return {
        ...prev,
        products: [...prev.products, product],
        catalogs: prev.catalogs.map((c) =>
          c.id === product.catalog_id ? { ...c, total_products: c.total_products + 1 } : c,
        ),
      };
    });
  }, []);

  const handleProductUpdated = React.useCallback(
    (previousCatalogId: string, product: ZaloProductDTO) => {
      setBusiness((prev) => {
        if (!prev) return prev;
        const catalogChanged = previousCatalogId !== product.catalog_id;
        return {
          ...prev,
          products: prev.products.map((p) => (p.id === product.id ? product : p)),
          catalogs: catalogChanged
            ? prev.catalogs.map((c) => {
                if (c.id === previousCatalogId) {
                  return { ...c, total_products: Math.max(0, c.total_products - 1) };
                }
                if (c.id === product.catalog_id) {
                  return { ...c, total_products: c.total_products + 1 };
                }
                return c;
              })
            : prev.catalogs,
        };
      });
    },
    [],
  );

  const handleProductDeleted = React.useCallback((product: ZaloProductDTO) => {
    setBusiness((prev) => {
      if (!prev) return prev;
      return {
        ...prev,
        products: prev.products.filter((p) => p.id !== product.id),
        catalogs: prev.catalogs.map((c) =>
          c.id === product.catalog_id
            ? { ...c, total_products: Math.max(0, c.total_products - 1) }
            : c,
        ),
      };
    });
  }, []);

  if (loading) {
    return <SectionLoadingSkeleton variant="list" rows={4} />;
  }

  return (
    <div className="flex flex-col gap-6">
      <ZaloBanksSection
        accountId={accountId}
        banks={banks}
        bankAccounts={bankAccounts}
        banksError={banksError}
        onRetry={() => void load()}
        onBankAccountsChange={setBankAccounts}
        onCompositionEnd={onCompositionEnd}
        blockImeEnter={blockImeEnter}
      />

      <Separator />

      <section className="flex flex-col gap-4" aria-labelledby="zalo-biz-heading">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <h3 id="zalo-biz-heading" className="font-heading text-sm font-medium">
              {t.connections.zaloSettings.businessHeading}
            </h3>
            {business?.is_business ? (
              <Badge variant="secondary">
                {t.connections.zaloSettings.businessVerifiedBadge}
              </Badge>
            ) : null}
            {business?.is_business && business.package_name ? (
              <Badge variant="outline">{business.package_name}</Badge>
            ) : null}
          </div>
        </div>

        {businessError ? (
          <LoadErrorAlert message={businessError} onRetry={() => void load()} />
        ) : !business?.is_business ? (
          <Alert>
            <BriefcaseBusinessIcon aria-hidden="true" />
            <AlertTitle>{t.connections.zaloSettings.businessHeading}</AlertTitle>
            <AlertDescription>{t.connections.zaloSettings.businessInactiveNotice}</AlertDescription>
          </Alert>
        ) : (
          <div className="flex flex-col gap-4">
            {hasAutonomousScope ? (
              <Alert variant="destructive">
                <TriangleAlertIcon aria-hidden="true" />
                <AlertTitle>{t.connections.zaloSettings.autoRepliesHeading}</AlertTitle>
                <AlertDescription>
                  {t.connections.zaloSettings.autonomousConflictWarning}
                </AlertDescription>
              </Alert>
            ) : null}

            <Accordion multiple defaultValue={["auto_replies", "catalogs", "products"]}>
              <AccordionItem value="auto_replies">
                <AccordionTrigger>
                  <span className="flex items-center gap-2">
                    <span>{t.connections.zaloSettings.autoRepliesHeading}</span>
                    <Badge variant="secondary" className="tabular-nums">
                      {formatNumber(business.auto_replies.length, locale)}
                    </Badge>
                  </span>
                </AccordionTrigger>
                <AccordionContent>
                  <ZaloAutoRepliesSection
                    accountId={accountId}
                    autoReplies={business.auto_replies}
                    onAutoRepliesChange={handleAutoRepliesChange}
                    onCompositionEnd={onCompositionEnd}
                    blockImeEnter={blockImeEnter}
                  />
                </AccordionContent>
              </AccordionItem>

              <AccordionItem value="catalogs">
                <AccordionTrigger>
                  <span className="flex items-center gap-2">
                    <span>{t.connections.zaloSettings.catalogsHeading}</span>
                    <Badge variant="secondary" className="tabular-nums">
                      {formatNumber(business.catalogs.length, locale)}
                    </Badge>
                  </span>
                </AccordionTrigger>
                <AccordionContent>
                  <ZaloCatalogsSection
                    accountId={accountId}
                    catalogs={business.catalogs}
                    onCatalogsChange={handleCatalogsChange}
                    onCatalogDeleted={handleCatalogDeleted}
                    onCompositionEnd={onCompositionEnd}
                    blockImeEnter={blockImeEnter}
                  />
                </AccordionContent>
              </AccordionItem>

              <AccordionItem value="products">
                <AccordionTrigger>
                  <span className="flex items-center gap-2">
                    <span>{t.connections.zaloSettings.productsHeading}</span>
                    <Badge variant="secondary" className="tabular-nums">
                      {formatNumber(business.products.length, locale)}
                    </Badge>
                  </span>
                </AccordionTrigger>
                <AccordionContent>
                  <ZaloProductsSection
                    accountId={accountId}
                    catalogs={business.catalogs}
                    products={business.products}
                    onProductCreated={handleProductCreated}
                    onProductUpdated={handleProductUpdated}
                    onProductDeleted={handleProductDeleted}
                    onCompositionEnd={onCompositionEnd}
                    blockImeEnter={blockImeEnter}
                  />
                </AccordionContent>
              </AccordionItem>
            </Accordion>
          </div>
        )}
      </section>
    </div>
  );
}
