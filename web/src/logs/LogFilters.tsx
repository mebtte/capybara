import { ListBox, Select, TextField } from "@heroui/react";
import { levels, modules } from "../api/logs";
import { SearchInput } from "../components/SearchInput";
import type { Filters } from "./entries";

interface ChoiceProps {
  label: string;
  value: string;
  options: Record<string, string>;
  change: (id: string) => void;
}

function Choice({ label, value, options, change }: ChoiceProps) {
  return (
    <Select aria-label={label} value={value} fullWidth onChange={key => {
      if (typeof key === "string" && Object.hasOwn(options, key)) change(key);
    }}>
      <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
      <Select.Popover>
        <ListBox>
          {Object.entries(options).map(([id, text]) => (
            <ListBox.Item key={id} id={id} textValue={text}>{text}</ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

const levelOptions = { all: "全部级别", ...Object.fromEntries(levels.map(level => [level, level])) };
const moduleOptions = { all: "全部模块", ...modules };

export function LogFilters({ value, change }: { value: Filters; change: (filters: Filters) => void }) {
  return (
    <div className="log-filters">
      <Choice label="日志级别" value={value.level} options={levelOptions} change={level => change({ ...value, level })} />
      <Choice label="日志模块" value={value.module} options={moduleOptions} change={module => change({ ...value, module })} />
      <TextField fullWidth aria-label="搜索日志" value={value.search} onChange={search => change({ ...value, search })}>
        <SearchInput placeholder="搜索日志或请求编号" />
      </TextField>
    </div>
  );
}
