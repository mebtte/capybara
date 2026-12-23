import { Label, ListBox, Select, Switch } from "@heroui/react";
import { strategies, type DohConfig, type DohState } from "../api/doh";
import { ProviderEditor, type Edit } from "./ProviderEditor";
import type { DohOutlets } from "./ProviderOutlet";
import { Providers } from "./Providers";
import type { SessionChange } from "./useDoh";

interface Props {
  config: DohConfig;
  proxy?: DohOutlets;
  health?: DohState["health"];
  disabled: boolean;
  edit?: Edit;
  setEdit: (item?: Edit) => void;
  onChange: SessionChange;
  update: (patch: Partial<DohConfig>) => void;
}

const strategyHelp = {
  auto: "由 dnsmasq 优先选择可用的服务商.",
  ordered: "按列表顺序依次尝试. 拖动服务商或使用箭头调整顺序.",
  parallel: "同时向所有服务商查询, 使用最先返回的结果.",
};

// 系统 DoH 可选代理出口并回退到原系统 DNS. 节点和订阅单独直连, 回退到 WAN DNS.
function fallbackHelp(enabled: boolean, system: boolean) {
  if (!system) return enabled
    ? "所有服务商均失败时, 使用 WAN 提供的 DNS, 节点和订阅域名可能以明文传输."
    : "所有服务商均失败时, 节点和订阅域名解析失败.";
  return enabled
    ? "所有服务商连续 3 次检查失败时, 临时使用原系统 DNS, 查询可能以明文传输. 任一家连续 2 次检查成功后自动切回."
    : "严格加密. 所有服务商不可用时, 默认上游解析暂停, 直到加密服务恢复.";
}

export function DohSettings({ config, health, proxy, disabled, edit, setEdit, onChange, update }: Props) {
  return (
    <>
      <div className="doh-settings">
        <div>
          <Select fullWidth isDisabled={disabled} value={config.strategy} onChange={key => {
            if (key === "auto" || key === "ordered" || key === "parallel") update({ strategy: key });
          }}>
            <Label>选择策略</Label>
            <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
            <Select.Popover><ListBox>
              {Object.entries(strategies).map(([id, label]) => (
                <ListBox.Item key={id} id={id} textValue={label}>{label}</ListBox.Item>
              ))}
            </ListBox></Select.Popover>
          </Select>
          <p className="text-muted">{!proxy && config.strategy === "auto"
            ? "优先使用上次成功的服务商, 失败后按顺序尝试其他服务商." : strategyHelp[config.strategy]}</p>
        </div>
        <div>
          <Switch isSelected={config.fallback} isDisabled={disabled} onChange={fallback => update({ fallback })}>
            <Switch.Content>
              <Label>{proxy ? "故障回退" : "回退到 WAN DNS"}</Label>
              <Switch.Control><Switch.Thumb /></Switch.Control>
            </Switch.Content>
          </Switch>
          <p className="text-muted">{fallbackHelp(config.fallback, !!proxy)}</p>
        </div>
      </div>
      <Providers key={JSON.stringify(config.providers)} config={config} health={health} disabled={disabled} proxy={proxy}
        onChange={onChange} edit={setEdit} update={update} />
      {edit && <ProviderEditor edit={edit} rows={config.providers} proxy={proxy} onChange={onChange}
        close={() => setEdit()} update={providers => update({ providers })} />}
    </>
  );
}
