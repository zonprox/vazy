import * as React from "react";
import { cn } from "cn";
import { getAccountColorDotClass } from "@/features/connections/account-colors";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/i18n/context";
import type { ZaloAccountDTO } from "@/lib/api";

const ZaloBusinessTab = React.lazy(() =>
  import("@/features/connections/zalo-business-tab").then((m) => ({ default: m.ZaloBusinessTab })),
);
const ZaloDevicesTab = React.lazy(() =>
  import("@/features/connections/zalo-devices-tab").then((m) => ({ default: m.ZaloDevicesTab })),
);
const ZaloLabelsTab = React.lazy(() =>
  import("@/features/connections/zalo-labels-tab").then((m) => ({ default: m.ZaloLabelsTab })),
);
const ZaloPrivacyTab = React.lazy(() =>
  import("@/features/connections/zalo-privacy-tab").then((m) => ({ default: m.ZaloPrivacyTab })),
);
const ZaloProfileTab = React.lazy(() =>
  import("@/features/connections/zalo-profile-tab").then((m) => ({ default: m.ZaloProfileTab })),
);
const ZaloQuickMessagesTab = React.lazy(() =>
  import("@/features/connections/zalo-quick-messages-tab").then((m) => ({
    default: m.ZaloQuickMessagesTab,
  })),
);

type SettingsTab =
  | "profile"
  | "privacy"
  | "devices"
  | "labels"
  | "quick_messages"
  | "business";

export function ZaloAccountSettingsSheet({
  account,
  onOpenChange,
  onAccountUpdated,
  onCompositionEnd,
  blockImeEnter,
}: {
  account: ZaloAccountDTO | null;
  onOpenChange: (open: boolean) => void;
  onAccountUpdated: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { t } = useI18n();
  const [activeTab, setActiveTab] = React.useState<SettingsTab>("profile");

  React.useEffect(() => {
    if (account) {
      setActiveTab("profile");
    }
  }, [account?.id]);

  return (
    <Sheet open={account !== null} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        closeLabel={t.common.close}
        className="flex w-full flex-col gap-0 overflow-hidden p-0 data-[side=right]:sm:max-w-2xl"
      >
        <SheetHeader className="px-6 py-4 pe-14">
          <SheetTitle>{t.connections.zaloSettings.title}</SheetTitle>
          <SheetDescription className="flex items-center gap-2">
            {account ? (
              <>
                <span
                  aria-hidden="true"
                  className={cn(
                    "size-2 shrink-0 rounded-full",
                    getAccountColorDotClass(account.color_tag),
                  )}
                />
                <span className="truncate font-medium text-foreground">{account.label}</span>
                {account.display_name || account.zalo_uid ? (
                  <span className="truncate">
                    · {account.display_name || account.zalo_uid}
                  </span>
                ) : null}
              </>
            ) : (
              <span>{t.connections.zaloSettings.selectAccountHint}</span>
            )}
          </SheetDescription>
        </SheetHeader>
        <Separator />

        {account ? (
          <Tabs
            value={activeTab}
            onValueChange={(val) => {
              if (
                val === "profile" ||
                val === "privacy" ||
                val === "devices" ||
                val === "labels" ||
                val === "quick_messages" ||
                val === "business"
              ) {
                setActiveTab(val);
              }
            }}
            className="flex min-h-0 flex-1 flex-col gap-0"
          >
            <div className="px-6 py-2.5">
              <TabsList className="w-full justify-start overflow-x-auto">
                <TabsTrigger value="profile">
                  {t.connections.zaloSettings.profileTab}
                </TabsTrigger>
                <TabsTrigger value="privacy">
                  {t.connections.zaloSettings.privacyTab}
                </TabsTrigger>
                <TabsTrigger value="devices">
                  {t.connections.zaloSettings.devicesTab}
                </TabsTrigger>
                <TabsTrigger value="labels">
                  {t.connections.zaloSettings.labelsTab}
                </TabsTrigger>
                <TabsTrigger value="quick_messages">
                  {t.connections.zaloSettings.quickMessagesTab}
                </TabsTrigger>
                <TabsTrigger value="business">
                  {t.connections.zaloSettings.businessTab}
                </TabsTrigger>
              </TabsList>
            </div>
            <Separator />

            <ScrollArea className="min-h-0 flex-1">
              <div className="p-6">
                <React.Suspense
                  fallback={
                    <div
                      role="status"
                      className="flex items-center gap-2 py-8 text-sm text-muted-foreground"
                    >
                      <Spinner />
                      <span>{t.common.loading}</span>
                    </div>
                  }
                >
                  <TabsContent value="profile">
                    {activeTab === "profile" ? (
                      <ZaloProfileTab
                        accountId={account.id}
                        onAccountUpdated={onAccountUpdated}
                        onCompositionEnd={onCompositionEnd}
                        blockImeEnter={blockImeEnter}
                      />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="privacy">
                    {activeTab === "privacy" ? <ZaloPrivacyTab accountId={account.id} /> : null}
                  </TabsContent>

                  <TabsContent value="devices">
                    {activeTab === "devices" ? <ZaloDevicesTab accountId={account.id} /> : null}
                  </TabsContent>

                  <TabsContent value="labels">
                    {activeTab === "labels" ? (
                      <ZaloLabelsTab
                        accountId={account.id}
                        onCompositionEnd={onCompositionEnd}
                        blockImeEnter={blockImeEnter}
                      />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="quick_messages">
                    {activeTab === "quick_messages" ? (
                      <ZaloQuickMessagesTab
                        accountId={account.id}
                        onCompositionEnd={onCompositionEnd}
                        blockImeEnter={blockImeEnter}
                      />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="business">
                    {activeTab === "business" ? (
                      <ZaloBusinessTab
                        accountId={account.id}
                        onCompositionEnd={onCompositionEnd}
                        blockImeEnter={blockImeEnter}
                      />
                    ) : null}
                  </TabsContent>
                </React.Suspense>
              </div>
            </ScrollArea>
          </Tabs>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
