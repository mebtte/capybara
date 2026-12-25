import { Button, Card, Chip, Label, Spinner, Switch } from "@heroui/react";
import { useState } from "react";
import { Icon } from "../components/Icon";
import { allLogs, filterLogs } from "./entries";
import { LogFilters } from "./LogFilters";
import { LogRows } from "./LogRows";
import { DebugSwitch, LogExport } from "./LogTools";
import { PowerHistory } from "./PowerHistory";
import type { LogList, OnExpire } from "./useLogs";

const time = new Intl.DateTimeFormat("zh-CN", { timeStyle: "medium", hourCycle: "h23" });

export function LogActions({ logs }: { logs: LogList }) {
  return (
    <div className="status-actions">
      {logs.updated && <time dateTime={logs.updated.toISOString()}>{time.format(logs.updated)} 更新</time>}
      <Switch isSelected={logs.auto} onChange={logs.setAuto}>
        <Switch.Content>
          <Label>自动刷新</Label>
          <Switch.Control><Switch.Thumb /></Switch.Control>
        </Switch.Content>
      </Switch>
      <Button variant="secondary" aria-label="刷新" isPending={logs.busy} isDisabled={logs.saving} onPress={logs.refresh}>
        <Icon name="refresh" /><span>刷新</span>
      </Button>
    </div>
  );
}

export function LogsPage({ logs, onChange }: { logs: LogList; onChange: OnExpire }) {
  const [filters, setFilters] = useState(allLogs);
  const { snapshot, error, saveError } = logs;
  const rows = snapshot ? filterLogs(snapshot.entries, filters) : [];
  return (
    <Card className="log-list">
      <Card.Header>
        <Card.Title>服务日志 {snapshot && <Chip size="sm" variant="secondary">{rows.length}</Chip>}</Card.Title>
        {snapshot && <DebugSwitch state={snapshot} logs={logs} />}
        <PowerHistory routerTime={snapshot?.serverTime} onChange={onChange} />
        {snapshot && <LogExport rows={rows} onChange={onChange} />}
      </Card.Header>
      {!snapshot && !error && <Spinner className="mx-auto my-10" />}
      {error && (
        <div className="flex flex-wrap items-center gap-3">
          <span className="text-danger">{error}</span>
          <Button size="sm" variant="secondary" isDisabled={logs.busy} onPress={logs.refresh}>重新加载</Button>
        </div>
      )}
      {snapshot && (
        <>
          {saveError && <p role="alert" className="text-sm text-danger">{saveError}</p>}
          <LogFilters value={filters} change={setFilters} />
          {rows.length ? <LogRows rows={rows} /> : (
            <div className="log-empty">
              <Icon name="logs" />{snapshot.entries.length ? "没有匹配的日志" : "暂无服务日志"}
            </div>
          )}
        </>
      )}
    </Card>
  );
}
