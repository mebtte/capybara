import { Button, Modal, Tooltip } from "@heroui/react";
import type { Summary } from "../api/tasks";
import { Icon } from "../components/Icon";
import { historySequence, RunHistory } from "./History";

interface Props {
  task: Summary;
  timezone: string;
  busy: boolean;
  onChange: (session: null) => void;
}

export function HistoryDialog({ task, timezone, busy, onChange }: Props) {
  return (
    <Modal>
      <Tooltip delay={400}>
        <Button size="sm" isIconOnly variant="ghost" aria-label={"运行日志 " + task.name} isDisabled={busy}>
          <Icon name="logs" />
        </Button>
        <Tooltip.Content>运行日志</Tooltip.Content>
      </Tooltip>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg" scroll="inside">
          <Modal.Dialog className="task-log">
            <Modal.Header className="gap-2">
              <div className="task-row">
                <Modal.Heading>运行日志</Modal.Heading>
                <Button isIconOnly slot="close" variant="ghost" aria-label="关闭"><Icon name="close" /></Button>
              </div>
              <div className="task-row text-sm">
                <bdi className="font-medium wrap-anywhere">{task.name}</bdi>
                <span className="text-muted">保留最近 90 天</span>
              </div>
            </Modal.Header>
            <Modal.Body>
              <RunHistory id={task.id} sequence={historySequence(task)} timezone={timezone} onChange={onChange} />
            </Modal.Body>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
