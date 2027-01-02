import type * as React from "react";
import { cn } from "cn";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Item, ItemActions } from "@/components/ui/item";

export interface BulkSelectionBarProps {
  ariaLabel: string;
  selectAllAriaLabel: string;
  allVisibleSelected: boolean;
  someVisibleSelected: boolean;
  selectedCount: number;
  selectedCountLabel: string;
  showSelectAllFiltered?: boolean;
  selectAllFilteredLabel?: string;
  onSelectAllFiltered?: () => void;
  clearSelectionLabel: string;
  onToggleVisibleSelection: () => void;
  onClearSelection: () => void;
  disabled?: boolean;
  sticky?: boolean;
  className?: string;
  actions: React.ReactNode;
}

export function BulkSelectionBar({
  ariaLabel,
  selectAllAriaLabel,
  allVisibleSelected,
  someVisibleSelected,
  selectedCount,
  selectedCountLabel,
  showSelectAllFiltered = false,
  selectAllFilteredLabel,
  onSelectAllFiltered,
  clearSelectionLabel,
  onToggleVisibleSelection,
  onClearSelection,
  disabled = false,
  sticky = true,
  className,
  actions,
}: BulkSelectionBarProps) {
  return (
    <Item
      variant="floating"
      size="sm"
      role="region"
      aria-label={ariaLabel}
      data-slot="bulk-selection-bar"
      className={cn(sticky && "sticky top-16 z-10", "justify-between gap-3", className)}
    >
      <div className="flex flex-wrap items-center gap-2.5">
        <Checkbox
          checked={allVisibleSelected}
          indeterminate={someVisibleSelected}
          disabled={disabled}
          aria-label={selectAllAriaLabel}
          onCheckedChange={onToggleVisibleSelection}
        />
        <Badge variant={selectedCount > 0 ? "secondary" : "outline"} className="tabular-nums">
          {selectedCountLabel}
        </Badge>
        {showSelectAllFiltered && selectAllFilteredLabel && onSelectAllFiltered ? (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={disabled}
            onClick={onSelectAllFiltered}
          >
            {selectAllFilteredLabel}
          </Button>
        ) : null}
        {selectedCount > 0 ? (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={disabled}
            onClick={onClearSelection}
          >
            {clearSelectionLabel}
          </Button>
        ) : null}
      </div>

      <ItemActions className="ms-auto justify-end">{actions}</ItemActions>
    </Item>
  );
}
