import { cn } from "cn";
import { QrCodeIcon } from "lucide-react";
import { AspectRatio } from "@/components/ui/aspect-ratio";
import { sanitizeImageSrc } from "@/lib/media-url";

export function QrCodeFrame({
  src,
  alt,
  className,
}: {
  src?: string | null | undefined;
  alt: string;
  className?: string;
}) {
  const safeSrc = sanitizeImageSrc(src);

  return (
    <div
      className={cn(
        "w-56 max-w-full rounded-3xl border border-border/80 bg-qr-canvas p-3.5 shadow-xs",
        className,
      )}
    >
      <AspectRatio ratio="square" className="flex items-center justify-center overflow-hidden rounded-2xl">
        {safeSrc ? (
          <img
            src={safeSrc}
            alt={alt}
            decoding="async"
            className="size-full object-contain"
          />
        ) : (
          <QrCodeIcon className="size-12 text-muted-foreground/50" aria-hidden="true" />
        )}
      </AspectRatio>
    </div>
  );
}
