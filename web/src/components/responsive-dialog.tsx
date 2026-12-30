import * as React from "react";
import { cn } from "cn";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Drawer,
  DrawerClose,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/ui/drawer";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { useIsMobile } from "@/hooks/use-mobile";
import { useOptionalI18n } from "@/i18n/context";

const ResponsiveDialogContext = React.createContext<{ isMobile: boolean; busy: boolean }>({
  isMobile: false,
  busy: false,
});

export function ResponsiveDialog({
  open,
  onOpenChange,
  busy = false,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  busy?: boolean;
  children: React.ReactNode;
}) {
  const isMobile = useIsMobile();
  const handleOpenChange = React.useCallback(
    (next: boolean) => {
      if (!next && busy) return;
      onOpenChange(next);
    },
    [busy, onOpenChange],
  );

  const contextValue = React.useMemo(() => ({ isMobile, busy }), [isMobile, busy]);

  return (
    <ResponsiveDialogContext value={contextValue}>
      {isMobile ? (
        <Drawer open={open} onOpenChange={handleOpenChange} showSwipeHandle>
          {children}
        </Drawer>
      ) : (
        <Dialog open={open} onOpenChange={handleOpenChange}>
          {children}
        </Dialog>
      )}
    </ResponsiveDialogContext>
  );
}

export function ResponsiveDialogContent({
  className,
  closeLabel,
  showCloseButton = true,
  initialFocus,
  finalFocus,
  children,
}: {
  className?: string;
  closeLabel?: string;
  showCloseButton?: boolean;
  initialFocus?: React.ComponentProps<typeof DialogContent>["initialFocus"];
  finalFocus?: React.ComponentProps<typeof DialogContent>["finalFocus"];
  children: React.ReactNode;
}) {
  const { isMobile, busy } = React.useContext(ResponsiveDialogContext);
  const { t } = useOptionalI18n();
  const resolvedCloseLabel = closeLabel ?? t.common.close;

  if (isMobile) {
    return (
      <DrawerContent
        showCloseButton={showCloseButton}
        closeLabel={resolvedCloseLabel}
        closeDisabled={busy}
        initialFocus={initialFocus}
        finalFocus={finalFocus}
        className={cn("max-h-[90dvh]", className)}
      >
        {children}
      </DrawerContent>
    );
  }

  return (
    <DialogContent
      showCloseButton={showCloseButton}
      closeLabel={resolvedCloseLabel}
      closeDisabled={busy}
      initialFocus={initialFocus}
      finalFocus={finalFocus}
      className={cn("overflow-clip", className)}
    >
      {children}
    </DialogContent>
  );
}

export function ResponsiveDialogHeader({
  className,
  children,
}: {
  className?: string;
  children: React.ReactNode;
}) {
  const { isMobile } = React.useContext(ResponsiveDialogContext);
  if (isMobile) {
    return (
      <DrawerHeader
        className={cn(
          "px-5 pt-3 pb-2 group-has-data-[slot=drawer-close]/drawer-popup:pe-14 text-start group-data-[swipe-axis=y]/drawer-popup:text-start",
          className,
        )}
      >
        {children}
      </DrawerHeader>
    );
  }
  return <DialogHeader className={cn("shrink-0", className)}>{children}</DialogHeader>;
}

export function ResponsiveDialogTitle({
  className,
  children,
}: {
  className?: string;
  children: React.ReactNode;
}) {
  const { isMobile } = React.useContext(ResponsiveDialogContext);
  if (isMobile) {
    return <DrawerTitle className={className}>{children}</DrawerTitle>;
  }
  return <DialogTitle className={className}>{children}</DialogTitle>;
}

export function ResponsiveDialogDescription({
  className,
  children,
}: {
  className?: string;
  children: React.ReactNode;
}) {
  const { isMobile } = React.useContext(ResponsiveDialogContext);
  if (isMobile) {
    return <DrawerDescription className={className}>{children}</DrawerDescription>;
  }
  return <DialogDescription className={className}>{children}</DialogDescription>;
}

export function ResponsiveDialogBody({
  className,
  children,
}: {
  className?: string;
  children: React.ReactNode;
}) {
  const { isMobile } = React.useContext(ResponsiveDialogContext);
  if (isMobile) {
    return (
      <ScrollArea className="min-h-0 flex-1" viewportClassName="scroll-fade-y">
        <div className={cn("px-5 py-3", className)}>{children}</div>
      </ScrollArea>
    );
  }
  return (
    <ScrollArea
      className="-mx-6 min-h-0 flex-1"
      viewportClassName={cn("scroll-fade-y px-6 py-0.5", className)}
    >
      {children}
    </ScrollArea>
  );
}

export function ResponsiveDialogFooter({
  className,
  showCloseButton = false,
  closeLabel,
  children,
}: {
  className?: string;
  showCloseButton?: boolean;
  closeLabel?: string;
  children?: React.ReactNode;
}) {
  const { isMobile, busy } = React.useContext(ResponsiveDialogContext);
  const { t } = useOptionalI18n();
  const resolvedCloseLabel = closeLabel ?? t.common.close;

  if (isMobile) {
    return (
      <>
        <Separator />
        <DrawerFooter className={cn("px-5 pt-3 pb-5", className)}>
          {children}
          {showCloseButton ? (
            <DrawerClose
              disabled={busy}
              render={<Button type="button" variant="outline" disabled={busy} className="w-full" />}
            >
              {resolvedCloseLabel}
            </DrawerClose>
          ) : null}
        </DrawerFooter>
      </>
    );
  }

  return (
    <DialogFooter
      showCloseButton={showCloseButton}
      closeLabel={resolvedCloseLabel}
      closeDisabled={busy}
      className={cn("shrink-0", className)}
    >
      {children}
    </DialogFooter>
  );
}
