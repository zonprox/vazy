import { cn } from "cn";
import { QrCodeIcon } from "lucide-react";
import { AspectRatio } from "@/components/ui/aspect-ratio";
import { Card, CardContent } from "@/components/ui/card";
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
    <Card size="sm" variant="surface" className={cn("w-56 max-w-full", className)}>
      <CardContent>
        <AspectRatio
          ratio="square"
          className={cn(
            "flex items-center justify-center overflow-clip rounded-2xl p-2",
            safeSrc ? "bg-qr-canvas" : "bg-muted",
          )}
        >
          {safeSrc ? (
            <img
              src={safeSrc}
              alt={alt}
              decoding="async"
              className="size-full object-contain"
            />
          ) : (
            <QrCodeIcon className="size-12 text-muted-foreground" aria-hidden="true" />
          )}
        </AspectRatio>
      </CardContent>
    </Card>
  );
}
