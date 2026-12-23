import { Button, Card, Chip, Spinner, Tabs } from "@heroui/react";
import { useEffect, useState } from "react";
import { maxRules, type DnsRule, type DnsSubscription } from "../api/dnsConfig";
import { changeDnsRules, loadDnsRules, type DnsCommand } from "../api/dnsRules";
import { message, SessionError } from "../api/session";
import { Icon } from "../components/Icon";
import { RuleRanking } from "../dnsStats/Ranking";
import { StatsPanel } from "../dnsStats/StatsPanel";
import { useDnsStats } from "../dnsStats/useDnsStats";
import { useDohOutlets } from "../doh/ProviderOutlet";
import { useSetting } from "../hooks/useSetting";
import { SyncPanel } from "../webdav/SyncPanel";
import { CustomRules } from "./CustomRules";
import { HostEditor, type RuleEdit } from "./HostEditor";
import { LookupDialog } from "./LookupDialog";
import { SubscriptionEditor, type SubscriptionEdit } from "./SubscriptionEditor";
import { Subscriptions } from "./Subscriptions";

export function HostsPage({ onChange }: { onChange: (session: null) => void }) {
  const stats = useDnsStats();
  const [selected, setTab] = useState<"stats" | "rules" | "subscriptions">();
  const tab = selected ?? (stats.coverage.rules ? "stats" : "rules");
  // 首次有记录时默认展示统计. 开始操作或刷新后保持用户所在的面板.
  useEffect(() => {
    if (!selected && (stats.report || stats.error)) setTab(tab);
  }, [selected, stats.report, stats.error, tab]);
  const [rule, setRule] = useState<RuleEdit>();
  const [feed, setFeed] = useState<SubscriptionEdit>();
  const [lookup, setLookup] = useState(false);
  const [posting, setPosting] = useState(false);
  const [failure, setFailure] = useState("");
  // 编辑期间冻结两个列表和版本, 提交与同步均按实际修改范围使用各自的版本.
  const paused = !!rule || !!feed || posting;
  const { saved, apply, error, retry } = useSetting(loadDnsRules, onChange, paused ? null : 0);
  const proxy = useDohOutlets(onChange, tab === "subscriptions" && (!!feed || !!saved?.subscriptions.some(s => s.target)));
  useEffect(() => {
    if (paused) return;
    const updating = saved?.running || saved?.subscriptions.some(s => s.pending);
    if (!error && !updating && (!saved || tab !== "subscriptions")) return;
    const timer = setTimeout(retry, error ? 5000 : updating ? 1200 : 30000);
    return () => clearTimeout(timer);
  }, [tab, paused, saved, error, retry]);

  if (!saved) return error ? (
    <div className="host-line"><span className="text-danger">{error}</span>
      <Button variant="secondary" onPress={retry}>重新加载</Button>
    </div>
  ) : <Spinner className="mx-auto my-10" />;

  const { rules, revision, subscriptions, subscriptionsRevision, customRevision, presetRevision, running } = saved;
  const reload = async () => apply(await loadDnsRules());
  const close = () => { setRule(undefined); setFeed(undefined); };
  const saveRules = (rows: DnsRule[]) => submit({ action: "rules", revision, rules: rows });
  const saveFeed = (subscription: DnsSubscription) => submit({ action: "save", revision: subscriptionsRevision, subscription });
  // 排序仅核对当前分组的 ID 序列. 其它组和订阅设置的修改均由服务端保留.
  const reorder = (preset: boolean, ids: string[]) => submit({
    action: "reorder", revision: (preset ? presetRevision : customRevision) ?? subscriptionsRevision, preset, ids,
  });
  const update = (id: string) => submit({ action: "update", revision: subscriptionsRevision, id });
  async function submit(command: DnsCommand) {
    setPosting(true);
    setFailure("");
    try {
      apply(await changeDnsRules(command));
    } catch (cause) {
      // 表单冲突保留草稿并要求重新核对. 快捷开关冲突刷新为服务器最新状态.
      if (rule || feed) throw cause;
      const stale = cause instanceof SessionError && cause.status === 412;
      setFailure(stale && command.action === "reorder" ? "订阅列表已变化, 请核对最新顺序后重新调整." : message(cause));
      if (stale) retry();
    } finally {
      setPosting(false);
    }
  }

  const sync = { busy: paused, onChange, reload: retry };
  return (
    <Card className="host-list">
      <div className="host-line">
        <Card.Title><Icon name="hosts" />域名规则</Card.Title>
        <Button size="sm" variant="secondary" onPress={() => setLookup(true)}><Icon name="search" />查询规则</Button>
      </div>
      <p className="text-muted">优先匹配自定义规则, 再依次匹配自定义订阅和预置订阅.</p>
      {error && <div role="alert" className="host-line text-danger">{error}
        <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
      </div>}
      {(failure || saved.error) && <p role="alert" className="text-danger">{failure || saved.error}</p>}
      {posting && !rule && !feed && <p role="status" className="flex items-center gap-2"><Spinner size="sm" />正在应用</p>}
      <Tabs selectedKey={tab} className="min-w-0 gap-4" onSelectionChange={key => {
        if (key === "stats" || key === "rules" || key === "subscriptions") setTab(key);
      }}>
        <div className="host-line">
          <Tabs.ListContainer>
            <Tabs.List aria-label="域名规则">
              <Tabs.Tab id="stats" className="h-10 w-auto px-3 whitespace-nowrap">统计<Tabs.Indicator /></Tabs.Tab>
              <Tabs.Tab id="rules" className="h-10 w-auto gap-1 px-2.5 whitespace-nowrap">自定义<Chip size="sm">{rules.length}</Chip><Tabs.Indicator /></Tabs.Tab>
              <Tabs.Tab id="subscriptions" className="h-10 w-auto px-3 whitespace-nowrap">订阅<Tabs.Indicator /></Tabs.Tab>
            </Tabs.List>
          </Tabs.ListContainer>
          {tab === "rules" ? <Button size="sm" isDisabled={paused || rules.length >= maxRules} onPress={() => setRule({})}>
            <Icon name="plus" />添加规则
          </Button> : tab === "subscriptions" && <Button size="sm" variant="secondary" isDisabled={paused || running || !subscriptions.some(s => s.enabled)}
            isPending={running} onPress={() => update("")}>
            {running ? <><Spinner size="sm" color="current" />正在更新</> : <><Icon name="refresh" />更新全部</>}
          </Button>}
        </div>
        <Tabs.Panel id="stats" className="flex flex-col gap-4 p-0">
          <StatsPanel />
          <RuleRanking subscriptions={subscriptions} />
        </Tabs.Panel>
        <Tabs.Panel id="rules" className="flex flex-col gap-4 p-0">
          <SyncPanel resource="hosts" revision={revision} {...sync} />
          <CustomRules rules={rules} busy={paused} edit={setRule} save={saveRules} />
          {rules.length >= maxRules && <p className="text-muted">最多添加 {maxRules} 条自定义规则.</p>}
        </Tabs.Panel>
        <Tabs.Panel id="subscriptions" className="flex flex-col gap-4 p-0">
          <Subscriptions rows={subscriptions} proxy={proxy} running={running} edit={setFeed} save={saveFeed}
            update={update} reorder={reorder} revision={subscriptionsRevision} {...sync} />
        </Tabs.Panel>
      </Tabs>
      {rule && <HostEditor {...rule} rules={rules} onClose={close} onReload={reload} onSave={saveRules} />}
      {feed && <SubscriptionEditor {...feed} subscriptions={subscriptions} onClose={close} onReload={reload} proxy={proxy}
        save={saveFeed} remove={id => submit({ action: "delete", revision: subscriptionsRevision, id })} />}
      {lookup && <LookupDialog close={() => setLookup(false)} onChange={onChange} />}
    </Card>
  );
}
