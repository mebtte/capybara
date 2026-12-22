import { ListBox, Select } from "@heroui/react";

interface Props {
  label: string;
  value: string;
  options: Record<string, string>;
  change: (key: string) => void;
}

export function Choice({ label, value, options, change }: Props) {
  return (
    <Select aria-label={label} value={value} fullWidth onChange={key => {
      if (typeof key === "string" && Object.hasOwn(options, key)) change(key);
    }}>
      <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
      <Select.Popover><ListBox>
        {Object.entries(options).map(([id, text]) => (
          <ListBox.Item key={id} id={id} textValue={text}>{text}</ListBox.Item>
        ))}
      </ListBox></Select.Popover>
    </Select>
  );
}
