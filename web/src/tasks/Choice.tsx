import { Label, ListBox, Select } from "@heroui/react";

interface Props {
  label: string;
  value: string;
  options: Record<string, string>;
  change: (key: string) => void;
  showLabel?: boolean;
  disabled?: boolean;
}

export function Choice({ label, value, options, change, showLabel, disabled }: Props) {
  return (
    <Select aria-label={showLabel ? undefined : label} value={value} fullWidth isDisabled={disabled} onChange={key => {
      if (typeof key === "string" && Object.hasOwn(options, key)) change(key);
    }}>
      {showLabel && <Label>{label}</Label>}
      <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
      <Select.Popover><ListBox>
        {Object.entries(options).map(([id, text]) => (
          <ListBox.Item key={id} id={id} textValue={text}>{text}</ListBox.Item>
        ))}
      </ListBox></Select.Popover>
    </Select>
  );
}
