import {
  ArchiveIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CircleAlertIcon,
  CircleCheckIcon,
  CircleDotIcon,
  CirclePauseIcon,
  ClockIcon,
  EyeIcon,
  EyeOffIcon,
  FlameIcon,
  MinusIcon,
  SparklesIcon,
  TriangleAlertIcon,
  UnplugIcon,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { useI18n } from "@/i18n/context";
import type { ProbeAvailability, TaskPriority, TaskStatus, ThreadMode } from "@/lib/api";

export function isTaskStatus(value: string): value is TaskStatus {
  return (
    value === "new" ||
    value === "in_progress" ||
    value === "waiting" ||
    value === "done" ||
    value === "overdue" ||
    value === "archived"
  );
}

export function isTaskPriority(value: string): value is TaskPriority {
  return value === "urgent" || value === "high" || value === "medium" || value === "low";
}

export function ScopeModeBadge({
  mode,
  className,
}: {
  mode: ThreadMode;
  className?: string;
}) {
  const { t } = useI18n();

  switch (mode) {
    case "autonomous":
      return (
        <Badge variant="brand" data-status-indicator="" className={className}>
          <BotIcon data-icon="inline-start" aria-hidden="true" />
          <span>{t.scopes.modeAutonomous}</span>
        </Badge>
      );
    case "copilot":
      return (
        <Badge variant="secondary" data-status-indicator="" className={className}>
          <SparklesIcon data-icon="inline-start" aria-hidden="true" />
          <span>{t.scopes.modeCopilot}</span>
        </Badge>
      );
    case "observe":
      return (
        <Badge variant="outline" data-status-indicator="" className={className}>
          <EyeIcon data-icon="inline-start" aria-hidden="true" />
          <span>{t.scopes.modeObserve}</span>
        </Badge>
      );
    case "ignore":
      return (
        <Badge variant="muted" data-status-indicator="" className={className}>
          <EyeOffIcon data-icon="inline-start" aria-hidden="true" />
          <span>{t.scopes.modeIgnore}</span>
        </Badge>
      );
  }
}

export function TaskStatusBadge({
  status,
  className,
}: {
  status: TaskStatus;
  className?: string;
}) {
  const { t } = useI18n();
  const label = t.tasks.statuses[status];

  switch (status) {
    case "done":
      return (
        <Badge variant="success" data-status-indicator="" className={className}>
          <CircleCheckIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "overdue":
      return (
        <Badge variant="destructive" data-status-indicator="" className={className}>
          <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "in_progress":
      return (
        <Badge variant="brand" data-status-indicator="" className={className}>
          <ClockIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "waiting":
      return (
        <Badge variant="warning" data-status-indicator="" className={className}>
          <CirclePauseIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "archived":
      return (
        <Badge variant="muted" data-status-indicator="" className={className}>
          <ArchiveIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "new":
      return (
        <Badge variant="secondary" data-status-indicator="" className={className}>
          <CircleDotIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
  }
}

export function TaskPriorityBadge({
  priority,
  className,
}: {
  priority: TaskPriority;
  className?: string;
}) {
  const { t } = useI18n();
  const label = t.tasks.priorities[priority];

  switch (priority) {
    case "urgent":
      return (
        <Badge variant="destructive" data-status-indicator="" className={className}>
          <FlameIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "high":
      return (
        <Badge variant="warning" data-status-indicator="" className={className}>
          <ArrowUpIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "medium":
      return (
        <Badge variant="secondary" data-status-indicator="" className={className}>
          <MinusIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "low":
      return (
        <Badge variant="outline" data-status-indicator="" className={className}>
          <ArrowDownIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
  }
}

export function BotStatusBadge({
  status,
  className,
}: {
  status: string;
  className?: string;
}) {
  const { t } = useI18n();
  const label =
    t.connections.botStatuses[status as keyof typeof t.connections.botStatuses] ?? status;

  if (status === "running") {
    return (
      <Badge variant="success" data-status-indicator="" className={className}>
        <CircleCheckIcon data-icon="inline-start" aria-hidden="true" />
        <span>{label}</span>
      </Badge>
    );
  }
  if (status === "quota_paused") {
    return (
      <Badge variant="warning" data-status-indicator="" className={className}>
        <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
        <span>{label}</span>
      </Badge>
    );
  }
  if (status === "error") {
    return (
      <Badge variant="destructive" data-status-indicator="" className={className}>
        <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
        <span>{label}</span>
      </Badge>
    );
  }
  return (
    <Badge variant="outline" data-status-indicator="" className={className}>
      <UnplugIcon data-icon="inline-start" aria-hidden="true" />
      <span>{label}</span>
    </Badge>
  );
}

export function AvailabilityBadge({
  status,
  className,
}: {
  status: ProbeAvailability;
  className?: string;
}) {
  const { t } = useI18n();
  const label = t.status.availability[status];

  switch (status) {
    case "available":
      return (
        <Badge variant="success" data-status-indicator="" className={className}>
          <CircleCheckIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "unconfigured":
      return (
        <Badge variant="warning" data-status-indicator="" className={className}>
          <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "error":
      return (
        <Badge variant="destructive" data-status-indicator="" className={className}>
          <CircleAlertIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
    case "unavailable":
    default:
      return (
        <Badge variant="muted" data-status-indicator="" className={className}>
          <CircleAlertIcon data-icon="inline-start" aria-hidden="true" />
          <span>{label}</span>
        </Badge>
      );
  }
}
