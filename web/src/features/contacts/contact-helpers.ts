import { formatContactNameText } from "@/components/contact-name";
import type { ZaloContactDTO } from "@/lib/api-zalo";

export { initialsFromName } from "@/lib/initials";
export { sanitizeImageSrc } from "@/lib/media-url";

export function contactLabel(contact: ZaloContactDTO): string {
  return formatContactNameText({
    displayName: contact.display_name,
    alias: contact.alias,
    originalName: contact.original_name,
    zaloName: contact.zalo_name,
    fallback: contact.user_id,
  });
}
