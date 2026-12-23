import { Label, ListBox, Select } from "@heroui/react";
import { subscriptionHours, type Subscription } from "../api/proxy";

type Hours = Subscription["updateHours"];

export function updateLabel(hours: Hours) {
  return hours ? `每 ${hours} 小时` : "不自动更新";
}

export function UpdateFrequency({ value, disabled, onChange }: { value: Hours; disabled: boolean; onChange: (hours: Hours) => void }) {
  return (
    <Select fullWidth isDisabled={disabled} value={String(value)} onChange={key => {
      const hours = subscriptionHours.find(n => String(n) === key);
      if (hours !== undefined) onChange(hours);
    }}>
      <Label>更新周期</Label>
      <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
      <Select.Popover><ListBox>
        {subscriptionHours.map(hours => (
          <ListBox.Item key={hours} id={String(hours)} textValue={updateLabel(hours)}>{updateLabel(hours)}</ListBox.Item>
        ))}
      </ListBox></Select.Popover>
    </Select>
  );
}
