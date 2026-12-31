import * as React from "react";
import { BriefcaseBusinessIcon, SparklesIcon, TriangleAlertIcon } from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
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
  const [activatingCatalogs, setActivatingCatalogs] = React.useState(false);

  const banksReqIdRef = React.useRef(0);
  const businessReqIdRef = React.useRef(0);

  const loadBanks = React.useCallback(async () => {
    const reqId = ++banksReqIdRef.current;
    setBanksError(null);
    try {
      const banksRes = await zaloApi.account.listBanks(accountId);
      if (banksReqIdRef.current !== reqId) return;
      setBanks(banksRes.banks);
      setBankAccounts(banksRes.accounts);
    } catch (err) {
      if (banksReqIdRef.current !== reqId) return;
      setBanks([]);
      setBankAccounts([]);
      setBanksError(err instanceof Error ? err.message : t.common.errorGeneric);
    }
  }, [accountId, t.common.errorGeneric]);

  const loadBusiness = React.useCallback(async () => {
    const reqId = ++businessReqIdRef.current;
    setBusinessError(null);
    const [bizRes, scopesRes] = await Promise.allSettled([
      zaloApi.account.getBusiness(accountId),
      api.scopes.list(accountId),
    ]);
    if (businessReqIdRef.current !== reqId) return;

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
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    let active = true;
    setLoading(true);
    void Promise.all([loadBanks(), loadBusiness()]).finally(() => {
      if (active) setLoading(false);
    });
    return () => {
      active = false;
      banksReqIdRef.current += 1;
      businessReqIdRef.current += 1;
    };
  }, [loadBanks, loadBusiness]);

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

  const handleActivateCatalogs = React.useCallback(async () => {
    if (activatingCatalogs) return;
    setActivatingCatalogs(true);
    try {
      await zaloApi.account.registerCatalog(accountId);
      toast.add({
        title: t.connections.zaloSettings.catalogsActivatedToast,
        type: "success",
      });
      await loadBusiness();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setActivatingCatalogs(false);
    }
  }, [accountId, activatingCatalogs, loadBusiness, t.common.errorGeneric, t.connections.zaloSettings.catalogsActivatedToast]);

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
        onRetry={() => void loadBanks()}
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
          <LoadErrorAlert message={businessError} onRetry={() => void loadBusiness()} />
        ) : !business?.is_business ? (
          <Alert>
            <BriefcaseBusinessIcon aria-hidden="true" />
            <AlertTitle>{t.connections.zaloSettings.businessHeading}</AlertTitle>
            <AlertDescription>{t.connections.zaloSettings.businessInactiveNotice}</AlertDescription>
            <AlertAction>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={activatingCatalogs}
                onClick={() => void handleActivateCatalogs()}
              >
                {activatingCatalogs ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <SparklesIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{t.connections.zaloSettings.activateCatalogsAction}</span>
              </Button>
            </AlertAction>
          </Alert>
        ) : (
          <div className="flex flex-col gap-4">
            {hasAutonomousScope ? (
              <Alert variant="warning">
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
                    onActivateCatalogs={handleActivateCatalogs}
                    activatingCatalogs={activatingCatalogs}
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
