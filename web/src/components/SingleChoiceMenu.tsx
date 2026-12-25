import { Button, Dropdown } from "@heroui/react";
import { Icon } from "./Icon";

interface Option<T> {
  value: T;
  name: string;
  icon?: Parameters<typeof Icon>[0]["name"];
  detail?: string;
}

interface Props<T> {
  label: string;
  options: readonly Option<T>[];
  value: T;
  onChange: (value: T) => void;
  disabled?: boolean;
  className?: string;
}

export function SingleChoiceMenu<T extends string | number>({
  label, options, value, onChange, disabled, className = "",
}: Props<T>) {
  const active = options.find(option => option.value === value);
  if (!active) return null;
  return (
    <Dropdown>
      <Button size="sm" variant="secondary" isDisabled={disabled} className={`choice-menu-trigger ${className}`}
        aria-label={label + ": " + active.name}>
        {active.icon && <Icon name={active.icon} />}
        <bdi className="min-w-0 truncate">{active.name}</bdi>
        {active.detail && <span className="text-xs text-muted">{active.detail}</span>}
        <Icon name="chevron" />
      </Button>
      <Dropdown.Popover placement="bottom end" className="choice-menu-popover">
        <Dropdown.Menu aria-label={label} selectionMode="single" selectedKeys={[String(value)]}
          disallowEmptySelection shouldCloseOnSelect onSelectionChange={keys => {
            const key = keys === "all" ? undefined : keys.values().next().value;
            const option = options.find(candidate => String(candidate.value) === key);
            if (option) onChange(option.value);
          }}>
          {options.map(option => (
            <Dropdown.Item key={option.value} id={String(option.value)} textValue={option.name}>
              <span className="choice-menu-option-label">
                {option.icon && <Icon name={option.icon} />}
                <bdi className="min-w-0 wrap-anywhere">{option.name}</bdi>
              </span>
              {option.detail && <span className="text-xs text-muted">{option.detail}</span>}
              <Dropdown.ItemIndicator />
            </Dropdown.Item>
          ))}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}
