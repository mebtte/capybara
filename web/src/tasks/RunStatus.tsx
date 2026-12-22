import { Chip } from "@heroui/react";
import { statuses, type Run } from "../api/tasks";

const colors = {
  running: "accent", success: "success", failed: "danger", timeout: "danger", skipped: "default", interrupted: "warning",
} as const;

export function RunStatus({ run }: { run: Run | null }) {
  return run ? (
    <Chip color={colors[run.status]} size="sm" variant="secondary">{statuses[run.status]}</Chip>
  ) : <span className="text-muted">尚未运行</span>;
}
