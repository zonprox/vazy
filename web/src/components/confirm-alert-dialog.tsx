import type * as React from "react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Spinner } from "@/components/ui/spinner";
import { useOptionalI18n } from "@/i18n/context";

export interface ConfirmAlertDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  confirmLabel?: string;
  cancelLabel?: string;
  variant?: "destructive" | "default" | "brand";
  size?: "default" | "sm";
  busy?: boolean;
  confirmIcon?: React.ReactNode;
  initialFocus?: React.ComponentProps<typeof AlertDialogContent>["initialFocus"];
  finalFocus?: React.ComponentProps<typeof AlertDialogContent>["finalFocus"];
  children?: React.ReactNode;
  onConfirm: () => void | Promise<void>;
}

export function ConfirmAlertDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  cancelLabel,
  variant = "destructive",
  size = "default",
  busy = false,
  confirmIcon,
  initialFocus,
  finalFocus,
  children,
  onConfirm,
}: ConfirmAlertDialogProps) {
  const { t } = useOptionalI18n();

  return (
    <AlertDialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <AlertDialogContent size={size} initialFocus={initialFocus} finalFocus={finalFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {children}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{cancelLabel ?? t.common.cancel}</AlertDialogCancel>
          <AlertDialogAction
            variant={variant}
            disabled={busy}
            onClick={() => void onConfirm()}
          >
            {busy ? <Spinner data-icon="inline-start" /> : confirmIcon}
            <span>{confirmLabel ?? t.common.delete}</span>
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
