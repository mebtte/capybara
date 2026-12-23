import { Button, Card, Chip, Spinner } from "@heroui/react";
import { useState } from "react";
import { wifiAPI, type WiFiAPI, type WiFiNetwork, type WiFiTrafficScope } from "../api/wifi";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { RadioDialog } from "./RadioDialog";
import { RadioList } from "./RadioList";
import type { EditableRadio } from "./radioOptions";
import { WiFiRow } from "./WiFiRow";
import type { WiFiAction } from "./actions";
import { WiFiDialog } from "./WiFiDialog";
import { WiFiHealthDialog } from "./WiFiHealthDialog";
import { WiFiTraffic } from "./WiFiTraffic";
import { usageLabel, WiFiTrafficFilter } from "./WiFiTrafficFilter";

interface Props {
  onChange: (session: null) => void;
  api?: WiFiAPI;
}

type Action = WiFiAction | { kind: "radio"; radio: EditableRadio } | { kind: "health"; network: WiFiNetwork };

export function WiFiPage({ onChange, api = wifiAPI }: Props) {
  const [action, setAction] = useState<Action>();
  // 列表和详情共用流量类型, 切换时直接使用本轮快照中的对应统计.
  const [scope, setScope] = useState<WiFiTrafficScope>("traffic");
  const filter = { scope, onSelect: setScope };
  // 编辑和检查期间冻结列表, 让提交结果成为下一次轮询的起点. 流量详情随列表一起刷新.
  const { saved, apply, clear, error, retry } = useSetting(api.loadWiFi, onChange, action ? null : 10_000);

  function closeDialog(stale: boolean) {
    // 关闭冲突弹窗时立即重新读取, 等最新列表返回后再开放编辑和删除.
    if (stale) clear();
    setAction(undefined);
  }

  if (error) return (
    <div className="flex flex-wrap items-center gap-3">
      <span className="text-danger">{error}</span>
      <Button variant="secondary" onPress={retry}>重新加载</Button>
    </div>
  );
  if (!saved) return <Spinner className="mx-auto my-10" />;

  const { radios, networks } = saved;
  return (
    <div className="wifi-stack">
      <RadioList radios={radios} onEdit={radio => setAction({ kind: "radio", radio })} />
      <Card className="wifi-list">
        <Card.Header>
          <Card.Title>WiFi 列表 <Chip size="sm" variant="secondary">{networks.length}</Chip></Card.Title>
          {networks.length > 0 && <WiFiTrafficFilter {...filter} />}
          <Button isDisabled={!radios.length} onPress={() => setAction({ kind: "add" })}>
            <Icon name="plus" />添加 WiFi
          </Button>
        </Card.Header>
        {networks.length ? (
          <div>
            <div className="wifi-row wifi-columns">
              <span>名称 / 网段</span><span>频段 / 运行状态</span><span>连接设备</span>
              <span>{usageLabel(scope)}</span><span>加密方式 / 访问权限</span><span>操作</span>
            </div>
            {networks.map(network => (
              <WiFiRow key={network.id} network={network} radios={radios}
                traffic={<WiFiTraffic network={network} config={saved} filter={filter} />}
                onCheck={() => setAction({ kind: "health", network })}
                onEdit={() => setAction({ kind: "edit", network })} />
            ))}
          </div>
        ) : (
          <div className="wifi-empty">
            <Icon name="wifi" />暂无 WiFi 网络
          </div>
        )}
      </Card>
      {action && (action.kind === "radio" ? (
        <RadioDialog api={api} radio={action.radio} networks={networks} onClose={closeDialog} onSave={apply} />
      ) : action.kind === "health" ? (
        <WiFiHealthDialog api={api} network={action.network} radios={radios} onClose={closeDialog} onChange={onChange} />
      ) : (
        <WiFiDialog api={api} action={action} config={saved} onClose={closeDialog} onSave={apply} />
      ))}
    </div>
  );
}
