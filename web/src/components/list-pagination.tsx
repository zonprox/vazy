import { cn } from "cn";
import {
  Pagination,
  PaginationButton,
  PaginationContent,
  PaginationEllipsis,
  PaginationItem,
  PaginationNext,
  PaginationPrevious,
} from "@/components/ui/pagination";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";

function buildPageTokens(current: number, total: number): Array<number | "ellipsis"> {
  if (total <= 7) {
    return Array.from({ length: total }, (_, idx) => idx + 1);
  }
  const pages = new Set<number>([1, total, current]);
  if (current > 1) pages.add(current - 1);
  if (current < total) pages.add(current + 1);
  if (current <= 3) {
    pages.add(2);
    pages.add(3);
    pages.add(4);
  }
  if (current >= total - 2) {
    pages.add(total - 1);
    pages.add(total - 2);
    pages.add(total - 3);
  }
  const sorted = [...pages].filter((p) => p >= 1 && p <= total).toSorted((a, b) => a - b);
  const tokens: Array<number | "ellipsis"> = [];
  for (let i = 0; i < sorted.length; i += 1) {
    const val = sorted[i]!;
    const prev = sorted[i - 1];
    if (prev !== undefined && val - prev > 1) {
      tokens.push("ellipsis");
    }
    tokens.push(val);
  }
  return tokens;
}

export function ListPagination({
  page,
  pageSize,
  totalItems,
  onPageChange,
  className,
}: {
  page: number;
  pageSize: number;
  totalItems: number;
  onPageChange: (nextPage: number) => void;
  className?: string;
}) {
  const { locale, t } = useI18n();
  if (pageSize <= 0 || totalItems <= 0) return null;
  const totalPages = Math.max(1, Math.ceil(totalItems / pageSize));
  if (totalPages <= 1) return null;

  const safePage = Math.min(Math.max(1, page), totalPages);
  const start = (safePage - 1) * pageSize + 1;
  const end = Math.min(totalItems, safePage * pageSize);
  const tokens = buildPageTokens(safePage, totalPages);

  return (
    <div
      className={cn(
        "flex flex-col items-center justify-between gap-2 sm:flex-row",
        className,
      )}
    >
      <p className="text-xs text-muted-foreground tabular-nums">
        {interpolate(t.common.pageSummary, {
          start: formatNumber(start, locale),
          end: formatNumber(end, locale),
          total: formatNumber(totalItems, locale),
        })}
      </p>
      <Pagination className="mx-0 w-auto justify-end">
        <PaginationContent>
          <PaginationItem>
            <PaginationPrevious
              disabled={safePage <= 1}
              onClick={() => onPageChange(safePage - 1)}
            />
          </PaginationItem>
          {tokens.map((tok, idx) => (
            <PaginationItem key={tok === "ellipsis" ? `ellipsis-${idx}` : tok}>
              {tok === "ellipsis" ? (
                <PaginationEllipsis />
              ) : (
                <PaginationButton
                  isActive={tok === safePage}
                  onClick={() => onPageChange(tok)}
                >
                  {formatNumber(tok, locale)}
                </PaginationButton>
              )}
            </PaginationItem>
          ))}
          <PaginationItem>
            <PaginationNext
              disabled={safePage >= totalPages}
              onClick={() => onPageChange(safePage + 1)}
            />
          </PaginationItem>
        </PaginationContent>
      </Pagination>
    </div>
  );
}
