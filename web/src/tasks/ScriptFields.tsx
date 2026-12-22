import { Input, Label, TextField } from "@heroui/react";
import { interpreters, type Interpreter } from "../api/tasks";
import { Choice } from "./Choice";
import { Code } from "./Code";
import type { Fields } from "./draft";

interface Props {
  fields: Extract<Fields, { code: string }>;
  available: Interpreter[];
  change: (fields: Fields) => void;
}

export function ScriptFields({ fields, available, change }: Props) {
  const options = Object.fromEntries(available.map(i => [i, interpreters[i]]));
  if (!options[fields.interpreter]) options[fields.interpreter] = interpreters[fields.interpreter] + " (缺失)";
  return (
    <>
      <div className="grid gap-2">
        <label className="font-medium" htmlFor="task-code">脚本内容</label>
        <Code code={fields.code} interpreter={fields.interpreter} change={code => change({ ...fields, code })} />
      </div>
      <div className="task-params">
        <div className="grid gap-1">
          <span className="font-medium">解释器</span>
          <Choice label="解释器" value={fields.interpreter} options={options}
            change={value => change({ ...fields, interpreter: value as Interpreter })} />
        </div>
        <TextField fullWidth value={fields.timeout} onChange={timeout => change({ ...fields, timeout })}>
          <Label>超时 (分钟)</Label>
          <Input type="number" min={1} max={1440} step={1} inputMode="numeric" />
        </TextField>
      </div>
      <p className="task-warning">脚本以 root 身份运行, 拥有路由器的完整系统权限. 请确认脚本内容可信.</p>
    </>
  );
}
