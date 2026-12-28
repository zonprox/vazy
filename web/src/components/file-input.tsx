import * as React from "react";
import { cn } from "cn";

import { Input } from "@/components/ui/input";

export interface FileInputProps
  extends Omit<React.ComponentProps<"input">, "type" | "onChange"> {
  onFilesChange: (files: FileList) => void;
}

/**
 * Canonical hidden file input backed by shadcn `<Input type="file" />`.
 * Automatically clears `input.value` after forwarding selected files so
 * re-selecting the same file path always triggers `onFilesChange`.
 */
export function FileInput({
  className,
  onFilesChange,
  tabIndex = -1,
  ...props
}: FileInputProps) {
  return (
    <Input
      type="file"
      tabIndex={tabIndex}
      aria-hidden="true"
      className={cn("sr-only", className)}
      onChange={(event) => {
        const { files } = event.currentTarget;
        if (files && files.length > 0) {
          onFilesChange(files);
        }
        event.currentTarget.value = "";
      }}
      {...props}
    />
  );
}
