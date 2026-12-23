import { Button, Label, ListBox, Select, Spinner, Switch, Tooltip } from "@heroui/react";
import { Icon } from "../components/Icon";

interface ChoiceProps<T extends string> {
  label: string;
  options: Record<T, string>;
  value: T;
  onChange: (value: T) => void;
  disabled?: boolean;
  compact?: boolean;
}

export function Choice<T extends string>({ label, options, value, onChange, disabled, compact }: ChoiceProps<T>) {
  return (
    <Select fullWidth aria-label={compact ? label : undefined} isDisabled={disabled} value={value}
      onChange={key => { if (typeof key === "string" && Object.hasOwn(options, key)) onChange(key as T); }}>
      {!compact && <Label>{label}</Label>}
      <Select.Trigger className="min-h-10"><Select.Value /><Select.Indicator /></Select.Trigger>
      <Select.Popover className="min-w-36"><ListBox>
        {Object.keys(options).map(key => (
          <ListBox.Item key={key} id={key} textValue={options[key as T]}>{options[key as T]}</ListBox.Item>
        ))}
      </ListBox></Select.Popover>
    </Select>
  );
}

interface ToggleProps {
  name?: string;
  enabled: boolean;
  disabled: boolean;
  onChange: (enabled: boolean) => void;
}

export function Toggle({ name, enabled, disabled, onChange }: ToggleProps) {
  return (
    <Switch aria-label={name ? "启用 " + name : undefined} isSelected={enabled} isDisabled={disabled} onChange={onChange}>
      <Switch.Content>
        {!name && <Label>启用</Label>}
        <Switch.Control><Switch.Thumb /></Switch.Control>
      </Switch.Content>
    </Switch>
  );
}

interface RowActionProps {
  action: "编辑" | "删除" | "更新";
  name: string;
  disabled: boolean;
  pending?: boolean;
  onPress: () => void;
}

const icons = { 编辑: "edit", 删除: "trash", 更新: "refresh" } as const;

export function RowAction({ action, name, disabled, pending, onPress }: RowActionProps) {
  return (
    <Tooltip delay={400}>
      <Button variant="ghost" isIconOnly size="sm" isPending={pending} isDisabled={disabled}
        className={"min-w-10 " + (action === "删除" ? "text-danger" : "")} aria-label={action + " " + name} onPress={onPress}>
        {pending ? <Spinner size="sm" color="current" /> : <Icon name={icons[action]} />}
      </Button>
      <Tooltip.Content>{action}</Tooltip.Content>
    </Tooltip>
  );
}
