import { Button } from "@heroui/react";
import { Icon } from "./Icon";

interface Props {
  date: string;
  index: number;
  last: number;
  select: (index: number) => void;
}

export function DayPicker({ date, index, last, select }: Props) {
  return (
    <div className="traffic-day-picker">
      <Button size="sm" variant="ghost" isIconOnly aria-label="前一天" isDisabled={index === 0}
        onPress={() => select(index - 1)}><Icon name="chevron" /></Button>
      <time dateTime={date}>{date}</time>
      <Button size="sm" variant="ghost" isIconOnly aria-label="后一天" isDisabled={index === last}
        onPress={() => select(index + 1)}><Icon name="chevron" /></Button>
    </div>
  );
}
