import { Button, Input, Label, Switch, ToggleButton } from "@heroui/react";
import { frequencies } from "../api/tasks";
import { Icon } from "../components/Icon";
import { Choice } from "./Choice";
import { dayOrder, encode, intervals, pad, toggle, weekdays, type Rule } from "./plans";

const steps = Object.fromEntries(intervals.map(n => [n, n + " 分钟"]));
const dates = Object.fromEntries(Array.from({ length: 31 }, (_, n) => [n + 1, `${n + 1} 日`]));
const minutes = Object.fromEntries(Array.from({ length: 60 }, (_, n) => [n, `第 ${pad(n)} 分`]));

interface Props {
  rule: Rule;
  index: number;
  edit: (rule: Rule) => void;
  remove: () => void;
}

export function RuleRow({ rule, index, edit, remove }: Props) {
  const { kind, enabled, days, time } = rule;
  const title = "计划 " + (index + 1);
  return (
    <section className="task-rule" aria-label={title}>
      <div className="task-row">
        <Switch aria-label={"启用" + title} isSelected={enabled} onChange={enabled => edit({ ...rule, enabled })}>
          <Switch.Content>
            <Switch.Control><Switch.Thumb /></Switch.Control>
            <Label>{title}</Label>
          </Switch.Content>
        </Switch>
        <Button size="sm" variant="ghost" isIconOnly aria-label={"删除" + title} onPress={remove}><Icon name="trash" /></Button>
      </div>
      <div className="task-params">
        <Choice label={title + " 频率"} value={kind} options={frequencies} change={next => edit({
          ...rule, kind: next as Rule["kind"], time: time || "03:00", cron: next === "cron" ? encode(rule).cron : rule.cron,
        })} />
        {kind === "step" ? (
          <Choice label={title + " 分钟间隔"} value={String(rule.interval)} options={steps}
            change={value => edit({ ...rule, interval: Number(value) })} />
        ) : kind === "hour" ? (
          <Choice label={title + " 分钟"} value={String(Number(time.slice(-2)))} options={minutes}
            change={value => edit({ ...rule, time: "00:" + pad(Number(value)) })} />
        ) : kind === "cron" ? <p className="text-xs text-muted">分 时 日 月 星期</p> : (
          <Input aria-label={title + " 运行时间"} type="time" step={60} value={time}
            onChange={e => edit({ ...rule, time: e.target.value })} />
        )}
      </div>
      {kind === "month" && (
        <Choice label={title + " 日期"} value={String(rule.day)} options={dates}
          change={value => edit({ ...rule, day: Number(value) })} />
      )}
      {kind === "week" && (
        <div role="group" aria-label={title + " 重复日期"} className="weekdays">
          {dayOrder.map(day => (
            <ToggleButton key={day} size="sm" isSelected={days.includes(day)}
              onChange={() => edit({ ...rule, days: toggle(days, day) })}>{weekdays[day]}</ToggleButton>
          ))}
        </div>
      )}
      {kind === "cron" && (
        <>
          <Input className="font-mono" fullWidth aria-label={title + " Cron 表达式"} placeholder="0 3 * * 1-5"
            value={rule.cron} spellCheck={false} autoComplete="off" autoCapitalize="off"
            onChange={e => edit({ ...rule, cron: e.target.value })} />
          <p className="text-xs text-muted">星期使用 0 到 6, 0 表示周日.</p>
        </>
      )}
    </section>
  );
}
