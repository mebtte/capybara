import { Button, Dropdown } from "@heroui/react";
import { Icon } from "../components/Icon";

interface Choice {
  id: string;
  name: string;
  reading: string;
  enabled: boolean;
  color?: string;
}

export function TemperaturePicker({ choices, onChange }: { choices: Choice[]; onChange: (visible: Set<string>) => void }) {
  return (
    <Dropdown>
      <Button size="sm" variant="secondary" className="temperature-menu-trigger">
        温度曲线<Icon name="chevron" />
      </Button>
      <Dropdown.Popover placement="bottom end" className="temperature-menu min-w-48">
        <Dropdown.Menu aria-label="显示温度曲线" selectionMode="multiple" shouldCloseOnSelect={false}
          selectedKeys={choices.filter(choice => choice.enabled).map(choice => choice.id)}
          onSelectionChange={keys => onChange(new Set(keys === "all" ? choices.map(choice => choice.id) : Array.from(keys, String)))}>
          {choices.map(({ id, name, reading, color }) => (
            <Dropdown.Item key={id} id={id} textValue={name}>
              <span className="temperature-option-info" style={{ color }}><span>{name}</span><strong>{reading}</strong></span>
              <Dropdown.ItemIndicator />
            </Dropdown.Item>
          ))}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}
