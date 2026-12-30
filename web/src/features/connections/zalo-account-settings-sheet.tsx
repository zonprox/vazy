import * as React from "react";
import {
  BriefcaseBusinessIcon,
  LaptopIcon,
  ShieldIcon,
  TagIcon,
  UserIcon,
  ZapIcon,
} from "lucide-react";
import { AccountColorDot } from "@/components/account-badge";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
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
  const [visitedTabs, setVisitedTabs] = React.useState<Set<SettingsTab>>(
    () => new Set<SettingsTab>(["profile"]),
  );

  React.useEffect(() => {
    if (account) {
      setActiveTab("profile");
      setVisitedTabs(new Set<SettingsTab>(["profile"]));
    }
  }, [account?.id]);

  return (
    <Sheet open={account !== null} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="flex flex-col gap-0 overflow-clip p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-3xl"
      >
        <SheetHeader className="px-6 py-4 pe-14">
          <SheetTitle>{t.connections.zaloSettings.title}</SheetTitle>
          <SheetDescription className="flex items-center gap-2">
            {account ? (
              <>
                <AccountColorDot colorTag={account.color_tag} />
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
              setActiveTab(val);
              setVisitedTabs((prev) => {
                if (prev.has(val)) return prev;
                const next = new Set(prev);
                next.add(val);
                return next;
              });
            }}
            className="flex min-h-0 flex-1 flex-col gap-0"
          >
            <div className="px-6 py-2.5">
              <TabsList className="w-full justify-start">
                <TabsTrigger value="profile" className="shrink-0">
                  <UserIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.zaloSettings.profileTab}</span>
                </TabsTrigger>
                <TabsTrigger value="privacy" className="shrink-0">
                  <ShieldIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.zaloSettings.privacyTab}</span>
                </TabsTrigger>
                <TabsTrigger value="devices" className="shrink-0">
                  <LaptopIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.zaloSettings.devicesTab}</span>
                </TabsTrigger>
                <TabsTrigger value="labels" className="shrink-0">
                  <TagIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.zaloSettings.labelsTab}</span>
                </TabsTrigger>
                <TabsTrigger value="quick_messages" className="shrink-0">
                  <ZapIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.zaloSettings.quickMessagesTab}</span>
                </TabsTrigger>
                <TabsTrigger value="business" className="shrink-0">
                  <BriefcaseBusinessIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.zaloSettings.businessTab}</span>
                </TabsTrigger>
              </TabsList>
            </div>
            <Separator />

            <ScrollArea className="min-h-0 flex-1" viewportClassName="scroll-fade-y">
              <div className="px-6 pb-6">
                <React.Suspense fallback={<SectionLoadingSkeleton variant="list" rows={3} />}>
                  <TabsContent value="profile" keepMounted className="pt-4">
                    {visitedTabs.has("profile") ? (
                      <ZaloProfileTab
                        accountId={account.id}
                        onAccountUpdated={onAccountUpdated}
                        onCompositionEnd={onCompositionEnd}
                        blockImeEnter={blockImeEnter}
                      />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="privacy" keepMounted className="pt-4">
                    {visitedTabs.has("privacy") ? (
                      <ZaloPrivacyTab accountId={account.id} />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="devices" keepMounted className="pt-4">
                    {visitedTabs.has("devices") ? (
                      <ZaloDevicesTab accountId={account.id} />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="labels" keepMounted className="pt-4">
                    {visitedTabs.has("labels") ? (
                      <ZaloLabelsTab
                        accountId={account.id}
                        onCompositionEnd={onCompositionEnd}
                        blockImeEnter={blockImeEnter}
                      />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="quick_messages" keepMounted className="pt-4">
                    {visitedTabs.has("quick_messages") ? (
                      <ZaloQuickMessagesTab
                        accountId={account.id}
                        onCompositionEnd={onCompositionEnd}
                        blockImeEnter={blockImeEnter}
                      />
                    ) : null}
                  </TabsContent>

                  <TabsContent value="business" keepMounted className="pt-4">
                    {visitedTabs.has("business") ? (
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
