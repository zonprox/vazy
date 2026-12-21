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
import { useIsMobile } from "@/hooks/use-mobile";
import { useOptionalI18n } from "@/i18n/context";

const ResponsiveDialogContext = React.createContext<{ isMobile: boolean }>({ isMobile: false });

export function ResponsiveDialog({
  open,
  onOpenChange,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  children: React.ReactNode;
}) {
  const isMobile = useIsMobile();

  return (
    <ResponsiveDialogContext.Provider value={{ isMobile }}>
      {isMobile ? (
        <Drawer open={open} onOpenChange={onOpenChange} showSwipeHandle>
          {children}
        </Drawer>
      ) : (
        <Dialog open={open} onOpenChange={onOpenChange}>
          {children}
        </Dialog>
      )}
    </ResponsiveDialogContext.Provider>
  );
}

export function ResponsiveDialogContent({
  className,
  closeLabel,
  children,
}: {
  className?: string;
  closeLabel?: string;
  children: React.ReactNode;
}) {
  const { isMobile } = React.useContext(ResponsiveDialogContext);
  const { t } = useOptionalI18n();
  const resolvedCloseLabel = closeLabel ?? t.common.close;

  if (isMobile) {
    return (
      <DrawerContent className={cn("max-h-[90dvh]", className)}>
        {children}
      </DrawerContent>
    );
  }

  return (
    <DialogContent closeLabel={resolvedCloseLabel} className={className}>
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
    return <DrawerHeader className={cn("px-5 pt-3 pb-2 text-start", className)}>{children}</DrawerHeader>;
  }
  return <DialogHeader className={className}>{children}</DialogHeader>;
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
      <div className={cn("min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-3", className)}>
        {children}
      </div>
    );
  }
  return <div className={cn("min-w-0", className)}>{children}</div>;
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
  const { isMobile } = React.useContext(ResponsiveDialogContext);
  const { t } = useOptionalI18n();
  const resolvedCloseLabel = closeLabel ?? t.common.close;

  if (isMobile) {
    return (
      <DrawerFooter className={cn("border-t border-border/60 px-5 pt-3 pb-5", className)}>
        {children}
        {showCloseButton ? (
          <DrawerClose render={<Button type="button" variant="outline" className="w-full" />}>
            {resolvedCloseLabel}
          </DrawerClose>
        ) : null}
      </DrawerFooter>
    );
  }

  return (
    <DialogFooter showCloseButton={showCloseButton} closeLabel={resolvedCloseLabel} className={className}>
      {children}
    </DialogFooter>
  );
}
